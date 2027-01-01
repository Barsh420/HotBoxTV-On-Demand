//go:build windows

// The HotBoxTV app window: a native Win32 window owned by HotBoxTV.exe with the WebView2 control inside it.
// The page runs in the Microsoft Edge WebView2 Runtime (part of Windows 10/11), not in an Edge browser
// window, so HotBoxTV has its own taskbar button, icon, window and storage.
//
// Pure Go (no cgo, no extra modules, no WebView2Loader.dll needed): the runtime is located the same way the
// official loader does it and its COM interfaces are called through their vtables.
package main

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	pShowWindow            = user32.NewProc("ShowWindow")
	pUpdateWindow          = user32.NewProc("UpdateWindow")
	pDestroyWindow         = user32.NewProc("DestroyWindow")
	pIsIconic              = user32.NewProc("IsIconic")
	pGetClientRect         = user32.NewProc("GetClientRect")
	pSetWindowPos          = user32.NewProc("SetWindowPos")
	pLoadCursorW           = user32.NewProc("LoadCursorW")
	pSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	pGetWindowPlacement    = user32.NewProc("GetWindowPlacement")
	pSetWindowPlacement    = user32.NewProc("SetWindowPlacement")
	pGetWindowLongPtrW     = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrW     = user32.NewProc("SetWindowLongPtrW")
	pGetWindowLongW        = user32.NewProc("GetWindowLongW")
	pSetWindowLongW        = user32.NewProc("SetWindowLongW")
	pMonitorFromWindow     = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	pGetDpiForWindow       = user32.NewProc("GetDpiForWindow")
	pCreateSolidBrush      = syscall.NewLazyDLL("gdi32.dll").NewProc("CreateSolidBrush")
	pShellExecuteW         = shell32.NewProc("ShellExecuteW")
	pCoTaskMemFree         = syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree")
	pDwmSetWindowAttribute = syscall.NewLazyDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	appClassName           = "HotBoxTVWindow"
	appTitle               = "HotBoxTV On Demand"
	appBg                  = [3]byte{0x0d, 0x04, 0x18} // --bg in style.css, shown while the page loads
	webview2Download       = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
	webviewFallbackShown   bool
	appClassReady          bool
	appWnd                 uintptr // the HotBoxTV window (0 when closed)
	pendingWnd             uintptr // window a controller is being created for
	ctrlPending            bool
	wvEnv, wvCtrl, wvView  uintptr // ICoreWebView2Environment / Controller / CoreWebView2
	wvState                int     // 0 = not started, 1 = environment being created, 2 = ready, -1 = unavailable
	fsOn                   bool
	fsStyle                uintptr
	fsPlace                windowPlacement
)

type rect struct{ left, top, right, bottom int32 }

type windowPlacement struct {
	length, flags, showCmd uint32
	ptMin, ptMax           point
	rcNormal               rect
}

type monitorInfo struct {
	cbSize    uint32
	rcMonitor rect
	rcWork    rect
	dwFlags   uint32
}

const (
	wsOverlappedWindow = 0x00CF0000
	wsVisible          = 0x10000000
	gwlStyle           = ^uintptr(15) // -16
)

// ---------- small COM helpers ----------

// comCall calls method idx of a COM object's vtable. Like syscall's Proc.Call, pointers converted to uintptr
// in the argument list stay on the heap and alive for the whole call.
//
//go:uintptrescapes
func comCall(obj uintptr, idx int, args ...uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	fn := *(*uintptr)(unsafe.Pointer(vtbl + uintptr(idx)*unsafe.Sizeof(uintptr(0))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{obj}, args...)...)
	return r
}

func failed(hr uintptr) bool { return int32(uint32(hr)) < 0 }
func comAddRef(obj uintptr)  { comCall(obj, 1) }
func comRelease(obj uintptr) {
	if obj != 0 {
		comCall(obj, 2)
	}
}

// wstr makes a UTF-16 string for a Windows/COM call; convert it with uintptr(...) inside the call's argument list.
func wstr(s string) unsafe.Pointer {
	p, _ := syscall.UTF16PtrFromString(s)
	return unsafe.Pointer(p)
}

// takeCoString reads a CoTaskMemAlloc'd LPWSTR returned by WebView2 and frees it.
func takeCoString(p uintptr) string {
	if p == 0 {
		return ""
	}
	var u []uint16
	for i := uintptr(0); ; i += 2 {
		c := *(*uint16)(unsafe.Pointer(p + i))
		if c == 0 {
			break
		}
		u = append(u, c)
	}
	pCoTaskMemFree.Call(p)
	return syscall.UTF16ToString(u)
}

// A handler object WebView2 calls back into: {vtbl*} with IUnknown + Invoke(this, a, b).
type comHandler struct{ vtbl *[4]uintptr }

var (
	handlers     []*comHandler // kept referenced so the GC never frees them
	cbAddRef     = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	cbRelease    = syscall.NewCallback(func(this uintptr) uintptr { return 1 })
	cbQueryIface = syscall.NewCallback(func(this, riid, ppv uintptr) uintptr {
		// Answer for IUnknown and the handler's own interface; refuse COM infrastructure interfaces
		// (IMarshal, IAgileObject, INoMarshal, ...) so nothing calls into methods we don't have.
		g := (*[16]byte)(unsafe.Pointer(riid))
		ole := g[8] == 0xC0 && g[9] == 0 && g[10] == 0 && g[11] == 0 && g[12] == 0 && g[13] == 0 && g[14] == 0 && g[15] == 0x46
		isUnknown := ole && g[0] == 0 && g[1] == 0 && g[2] == 0 && g[3] == 0 && g[4] == 0 && g[5] == 0 && g[6] == 0 && g[7] == 0
		agile := g[0] == 0x94 && g[1] == 0x2b && g[2] == 0xea && g[3] == 0x94     // IAgileObject 94ea2b94-...
		noMarshal := g[0] == 0xa5 && g[1] == 0xa7 && g[2] == 0xc6 && g[3] == 0xec // INoMarshal ecc6a7a5-...
		if (ole && !isUnknown) || agile || noMarshal {
			*(*uintptr)(unsafe.Pointer(ppv)) = 0
			return 0x80004002 // E_NOINTERFACE
		}
		*(*uintptr)(unsafe.Pointer(ppv)) = this
		return 0
	})
)

// WebView2 callback objects (made once; Go callbacks are a limited resource).
var envDone, ctrlDone, navStarting, newWindowReq, fullscreenCh, appWndProcCb uintptr

func init() {
	envDone = newHandler(onEnvironmentCreated)
	ctrlDone = newHandler(onControllerCreated)
	navStarting = newHandler(onNavigationStarting)
	newWindowReq = newHandler(onNewWindowRequested)
	fullscreenCh = newHandler(onFullScreenChanged)
	appWndProcCb = syscall.NewCallback(appWndProc)
}

func newHandler(invoke func(a, b uintptr) uintptr) uintptr {
	vt := &[4]uintptr{cbQueryIface, cbAddRef, cbRelease, syscall.NewCallback(func(this, a, b uintptr) uintptr { return invoke(a, b) })}
	h := &comHandler{vtbl: vt}
	handlers = append(handlers, h)
	return uintptr(unsafe.Pointer(h))
}

// ---------- finding the WebView2 Runtime ----------

func archDir() string {
	switch runtime.GOARCH {
	case "arm64":
		return "arm64"
	case "386":
		return "x86"
	}
	return "x64"
}

func regString(root syscall.Handle, path, name string, flags uint32) string {
	var k syscall.Handle
	p, _ := syscall.UTF16PtrFromString(path)
	if syscall.RegOpenKeyEx(root, p, 0, syscall.KEY_READ|flags, &k) != nil {
		return ""
	}
	defer syscall.RegCloseKey(k)
	n, _ := syscall.UTF16PtrFromString(name)
	var typ, size uint32
	if syscall.RegQueryValueEx(k, n, nil, &typ, nil, &size) != nil || size == 0 || (typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ) {
		return ""
	}
	buf := make([]uint16, size/2+1)
	if syscall.RegQueryValueEx(k, n, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil {
		return ""
	}
	return syscall.UTF16ToString(buf)
}

func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// findWebView2 returns the runtime's EmbeddedBrowserWebView.dll, or "" if the WebView2 Runtime isn't installed.
func findWebView2() string {
	const guid = `{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}` // Evergreen WebView2 Runtime
	const wow32 = 0x0200                                  // KEY_WOW64_32KEY: EdgeUpdate lives in the 32-bit registry view
	dllIn := func(versionDir string) string {
		if versionDir == "" {
			return ""
		}
		p := filepath.Join(versionDir, "EBWebView", archDir(), "EmbeddedBrowserWebView.dll")
		if _, err := os.Stat(p); err == nil {
			return p
		}
		return ""
	}
	var cands []string
	for _, root := range []syscall.Handle{syscall.HKEY_LOCAL_MACHINE, syscall.HKEY_CURRENT_USER} {
		cands = append(cands, regString(root, `SOFTWARE\Microsoft\EdgeUpdate\ClientState\`+guid, "EBWebView", wow32))
		if v := regString(root, `SOFTWARE\Microsoft\EdgeUpdate\Clients\`+guid, "pv", wow32); v != "" && v != "0.0.0.0" {
			for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
				if base != "" {
					cands = append(cands, filepath.Join(base, `Microsoft\EdgeWebView\Application`, v))
				}
			}
		}
	}
	for _, c := range cands {
		if p := dllIn(c); p != "" {
			return p
		}
	}
	// Last resort: newest version folder of a standard install.
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		dir := filepath.Join(base, `Microsoft\EdgeWebView\Application`)
		ents, _ := os.ReadDir(dir)
		var vers []string
		for _, e := range ents {
			if e.IsDir() && len(e.Name()) > 0 && e.Name()[0] >= '0' && e.Name()[0] <= '9' {
				vers = append(vers, e.Name())
			}
		}
		sort.Slice(vers, func(i, j int) bool { return versionLess(vers[j], vers[i]) })
		for _, v := range vers {
			if p := dllIn(filepath.Join(dir, v)); p != "" {
				return p
			}
		}
	}
	return ""
}

// startEnvironment begins creating the WebView2 environment; onEnvironmentCreated runs when it is ready.
func startEnvironment() bool {
	userData := filepath.Join(os.Getenv("LOCALAPPDATA"), "HotBoxTV On Demand", "WebView2")
	if os.Getenv("LOCALAPPDATA") == "" {
		exe, _ := os.Executable()
		userData = filepath.Join(filepath.Dir(exe), "data", "WebView2")
	}
	os.MkdirAll(userData, 0700)
	os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "0xFF0D0418") // same as appBg: no white flash while loading
	wvState = 1

	// The official WebView2Loader.dll, if someone placed one next to the exe.
	exe, _ := os.Executable()
	if loader := filepath.Join(filepath.Dir(exe), "WebView2Loader.dll"); fileExists(loader) {
		if proc := syscall.NewLazyDLL(loader).NewProc("CreateCoreWebView2EnvironmentWithOptions"); proc.Find() == nil {
			if hr, _, _ := proc.Call(0, uintptr(wstr(userData)), 0, envDone); !failed(hr) {
				return true
			}
		}
	}
	// The installed WebView2 Runtime, called directly (what WebView2Loader.dll does internally).
	dll := findWebView2()
	if dll == "" {
		return false
	}
	proc := syscall.NewLazyDLL(dll).NewProc("CreateWebViewEnvironmentWithOptionsInternal")
	if proc.Find() != nil {
		return false
	}
	// (checkRunningInstance, runtimeType 0 = installed, userDataFolder, options, completedHandler)
	hr, _, _ := proc.Call(1, 0, uintptr(wstr(userData)), 0, envDone)
	return !failed(hr)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func onEnvironmentCreated(hr, env uintptr) uintptr {
	if failed(hr) || env == 0 {
		webviewUnavailable()
		return 0
	}
	comAddRef(env)
	wvEnv = env
	wvState = 2
	if appWnd != 0 {
		createController(appWnd)
	}
	return 0
}

func createController(hwnd uintptr) {
	if ctrlPending {
		return // onControllerCreated will notice the new window and start again for it
	}
	pendingWnd, ctrlPending = hwnd, true
	if hr := comCall(wvEnv, 3, hwnd, ctrlDone); failed(hr) { // ICoreWebView2Environment::CreateCoreWebView2Controller
		ctrlPending = false
		webviewUnavailable()
	}
}

func onControllerCreated(hr, ctrl uintptr) uintptr {
	ctrlPending = false
	if pendingWnd != appWnd || appWnd == 0 { // the window was closed while WebView2 was starting
		if !failed(hr) && ctrl != 0 {
			comCall(ctrl, 24) // Close
		}
		if appWnd != 0 {
			createController(appWnd)
		}
		return 0
	}
	if failed(hr) || ctrl == 0 {
		webviewUnavailable()
		return 0
	}
	comAddRef(ctrl)
	wvCtrl = ctrl
	var view uintptr
	comCall(ctrl, 25, uintptr(unsafe.Pointer(&view))) // get_CoreWebView2 (already AddRef'd)
	if view == 0 {
		closeWebView()
		webviewUnavailable()
		return 0
	}
	wvView = view

	var settings uintptr // ICoreWebView2Settings
	if comCall(view, 3, uintptr(unsafe.Pointer(&settings))); settings != 0 {
		comCall(settings, 10, 0) // put_IsStatusBarEnabled(FALSE): no link-preview bubble, feels like an app
		comCall(settings, 12, 0) // put_AreDevToolsEnabled(FALSE)
		comRelease(settings)
	}
	var token int64
	comCall(view, 7, navStarting, uintptr(unsafe.Pointer(&token)))   // add_NavigationStarting
	comCall(view, 44, newWindowReq, uintptr(unsafe.Pointer(&token))) // add_NewWindowRequested
	comCall(view, 52, fullscreenCh, uintptr(unsafe.Pointer(&token))) // add_ContainsFullScreenElementChanged

	resizeWebView()
	comCall(ctrl, 4, 1)                                    // put_IsVisible(TRUE)
	comCall(view, 5, uintptr(wstr(trayApp+"/?shell=win"))) // Navigate (shell=win: the page may use the HotBoxTV player)
	comCall(ctrl, 12, 0)                                   // MoveFocus(PROGRAMMATIC) so the keyboard works right away
	return 0
}

// ---------- navigation: the app stays in the window, everything else opens in the normal browser ----------

func isAppURL(u string) bool {
	l := strings.ToLower(u)
	if l == "about:blank" {
		return true
	}
	port := trayApp[strings.LastIndex(trayApp, ":")+1:]
	for _, base := range []string{strings.ToLower(trayApp), "http://127.0.0.1:" + port} {
		if l == base || strings.HasPrefix(l, base+"/") || strings.HasPrefix(l, base+"?") || strings.HasPrefix(l, base+"#") {
			return true
		}
	}
	return false
}

func openExternal(u string) {
	l := strings.ToLower(u)
	if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
		pShellExecuteW.Call(0, uintptr(wstr("open")), uintptr(wstr(u)), 0, 0, 1) // SW_SHOWNORMAL, default browser
	}
}

func onNavigationStarting(sender, args uintptr) uintptr {
	var p uintptr
	comCall(args, 3, uintptr(unsafe.Pointer(&p))) // get_Uri
	u := takeCoString(p)
	if u != "" && !isAppURL(u) {
		comCall(args, 8, 1) // put_Cancel(TRUE)
		openExternal(u)
	}
	return 0
}

func onNewWindowRequested(sender, args uintptr) uintptr {
	var p uintptr
	comCall(args, 3, uintptr(unsafe.Pointer(&p))) // get_Uri
	u := takeCoString(p)
	comCall(args, 6, 1) // put_Handled(TRUE): no extra WebView2 popup windows
	if isAppURL(u) {
		comCall(sender, 5, uintptr(wstr(u))) // Navigate in the app window
	} else {
		openExternal(u) // Real-Debrid key page, Trakt, addon configure pages, trailers...
	}
	return 0
}

// ---------- fullscreen video ----------

func onFullScreenChanged(sender, args uintptr) uintptr {
	var on int32
	comCall(sender, 54, uintptr(unsafe.Pointer(&on))) // get_ContainsFullScreenElement
	setFullscreen(on != 0)
	return 0
}

func getStyle(hwnd uintptr) uintptr {
	if pGetWindowLongPtrW.Find() == nil {
		r, _, _ := pGetWindowLongPtrW.Call(hwnd, gwlStyle)
		return r
	}
	r, _, _ := pGetWindowLongW.Call(hwnd, gwlStyle)
	return r
}

func setStyle(hwnd, style uintptr) {
	if pSetWindowLongPtrW.Find() == nil {
		pSetWindowLongPtrW.Call(hwnd, gwlStyle, style)
		return
	}
	pSetWindowLongW.Call(hwnd, gwlStyle, style)
}

func setFullscreen(on bool) {
	if appWnd == 0 || on == fsOn {
		return
	}
	fsOn = on
	if on {
		fsPlace = windowPlacement{length: uint32(unsafe.Sizeof(windowPlacement{}))}
		pGetWindowPlacement.Call(appWnd, uintptr(unsafe.Pointer(&fsPlace)))
		fsStyle = getStyle(appWnd)
		setStyle(appWnd, fsStyle&^wsOverlappedWindow)
		mon, _, _ := pMonitorFromWindow.Call(appWnd, 2) // MONITOR_DEFAULTTONEAREST
		mi := monitorInfo{cbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
		pGetMonitorInfoW.Call(mon, uintptr(unsafe.Pointer(&mi)))
		r := mi.rcMonitor
		pSetWindowPos.Call(appWnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0x0200|0x0020|0x0040) // NOOWNERZORDER|FRAMECHANGED|SHOWWINDOW
	} else {
		setStyle(appWnd, fsStyle)
		pSetWindowPlacement.Call(appWnd, uintptr(unsafe.Pointer(&fsPlace)))
		pSetWindowPos.Call(appWnd, 0, 0, 0, 0, 0, 0x0001|0x0002|0x0004|0x0200|0x0020) // NOSIZE|NOMOVE|NOZORDER|NOOWNERZORDER|FRAMECHANGED
	}
	resizeWebView()
}

// ---------- the window ----------

func resizeWebView() {
	if wvCtrl == 0 || appWnd == 0 {
		return
	}
	var r rect
	pGetClientRect.Call(appWnd, uintptr(unsafe.Pointer(&r)))
	// ICoreWebView2Controller::put_Bounds(RECT) takes the RECT by value; how that is passed depends on the CPU.
	switch runtime.GOARCH {
	case "arm64": // 16-byte struct in two registers
		comCall(wvCtrl, 6, uintptr(uint64(uint32(r.left))|uint64(uint32(r.top))<<32), uintptr(uint64(uint32(r.right))|uint64(uint32(r.bottom))<<32))
	case "386": // on the stack
		comCall(wvCtrl, 6, uintptr(r.left), uintptr(r.top), uintptr(r.right), uintptr(r.bottom))
	default: // x64: by reference
		comCall(wvCtrl, 6, uintptr(unsafe.Pointer(&r)))
	}
}

func closeWebView() {
	if wvCtrl != 0 {
		comCall(wvCtrl, 24) // Close: stops playback and frees the page
	}
	comRelease(wvView)
	comRelease(wvCtrl)
	wvView, wvCtrl = 0, 0
	fsOn = false
}

func appWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case 0x0005: // WM_SIZE
		resizeWebView()
		return 0
	case 0x0003: // WM_MOVE
		if wvCtrl != 0 {
			comCall(wvCtrl, 23) // NotifyParentWindowPositionChanged (keeps dropdowns/popups in place)
		}
	case 0x0007: // WM_SETFOCUS
		if wvCtrl != 0 {
			comCall(wvCtrl, 12, 0) // MoveFocus(PROGRAMMATIC)
		}
		return 0
	case 0x0024: // WM_GETMINMAXINFO: don't let the window get unusably small
		mmi := (*[10]int32)(unsafe.Pointer(lparam))
		scale := int32(96)
		if pGetDpiForWindow.Find() == nil {
			if d, _, _ := pGetDpiForWindow.Call(hwnd); d != 0 {
				scale = int32(d)
			}
		}
		mmi[6], mmi[7] = 640*scale/96, 400*scale/96 // ptMinTrackSize
		return 0
	case 0x02E0: // WM_DPICHANGED: use the size Windows suggests for the new monitor
		r := (*rect)(unsafe.Pointer(lparam))
		pSetWindowPos.Call(hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), 0x0004|0x0010) // NOZORDER|NOACTIVATE
		return 0
	case 0x0002: // WM_DESTROY: closing the window keeps the server (and tray icon) running
		closeWebView()
		if hwnd == appWnd {
			appWnd = 0
		}
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func registerAppClass() {
	if appClassReady {
		return
	}
	hInst, _, _ := pGetModuleHandleW.Call(0)
	cursor, _, _ := pLoadCursorW.Call(0, 32512) // IDC_ARROW
	brush, _, _ := pCreateSolidBrush.Call(uintptr(appBg[0]) | uintptr(appBg[1])<<8 | uintptr(appBg[2])<<16)
	icon := appIcon()
	name, _ := syscall.UTF16PtrFromString(appClassName)
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		style:         0x0002 | 0x0001, // CS_HREDRAW | CS_VREDRAW
		lpfnWndProc:   appWndProcCb,
		hInstance:     hInst,
		hIcon:         icon,
		hCursor:       cursor,
		hbrBackground: brush,
		lpszClassName: name,
		hIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	appClassReady = true
}

// showAppWindow opens the HotBoxTV window, or brings it to the front if it is already open. UI thread only.
func showAppWindow() {
	if wvState == -1 {
		webviewFallback()
		return
	}
	if appWnd != 0 {
		if r, _, _ := pIsIconic.Call(appWnd); r != 0 {
			pShowWindow.Call(appWnd, 9) // SW_RESTORE
		} else {
			pShowWindow.Call(appWnd, 5) // SW_SHOW
		}
		pSetForegroundWindow.Call(appWnd)
		return
	}
	registerAppClass()

	// 80% of the screen's work area, centred.
	var work rect
	pSystemParametersInfoW.Call(0x0030, 0, uintptr(unsafe.Pointer(&work)), 0) // SPI_GETWORKAREA
	ww, wh := work.right-work.left, work.bottom-work.top
	w, h := ww*4/5, wh*5/6
	if ww <= 0 || wh <= 0 {
		w, h = 1280, 800
	}
	x, y := work.left+(ww-w)/2, work.top+(wh-h)/2

	hInst, _, _ := pGetModuleHandleW.Call(0)
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(wstr(appClassName)), uintptr(wstr(appTitle)), wsOverlappedWindow|0x02000000, // WS_CLIPCHILDREN
		uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, hInst, 0)
	if hwnd == 0 {
		webviewUnavailable()
		return
	}
	appWnd = hwnd
	if pDwmSetWindowAttribute.Find() == nil { // dark title bar to match the app (Windows 10 20H1+ / 11)
		dark := int32(1)
		if r, _, _ := pDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4); failed(r) {
			pDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
		}
	}
	pShowWindow.Call(hwnd, 5) // SW_SHOW
	pUpdateWindow.Call(hwnd)
	pSetForegroundWindow.Call(hwnd)

	switch wvState {
	case 2:
		createController(hwnd)
	case 0:
		if !startEnvironment() {
			webviewUnavailable()
		}
	} // 1: the environment is still starting; onEnvironmentCreated will fill this window
}

func closeAppWindow() {
	if appWnd != 0 {
		pDestroyWindow.Call(appWnd)
	}
}

// webviewUnavailable: WebView2 can't be used on this PC. Close the empty window and open the browser instead
// (posted, so it doesn't run inside a WebView2 callback).
func webviewUnavailable() {
	wvState = -1
	closeWebView()
	if appWnd != 0 {
		h := appWnd
		appWnd = 0
		pDestroyWindow.Call(h)
	}
	if trayHwnd != 0 {
		pPostMessageW.Call(trayHwnd, wmFallback, 0, 0)
	} else {
		webviewFallback()
	}
}

func webviewFallback() {
	openBrowser(trayApp)
	if webviewFallbackShown {
		return
	}
	webviewFallbackShown = true
	msg := "HotBoxTV opened in your web browser because the Microsoft Edge WebView2 Runtime isn't available on this PC.\n\n" +
		"Install the WebView2 Runtime (free, from Microsoft) to use the HotBoxTV app window.\n\nOpen the download page now?"
	if r, _, _ := pMessageBoxW.Call(0, uintptr(wstr(msg)), uintptr(wstr(appTitle)), 0x04|0x40); r == 6 { // MB_YESNO|MB_ICONINFORMATION, IDYES
		openExternal(webview2Download)
	}
}
