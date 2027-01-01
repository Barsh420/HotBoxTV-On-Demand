//go:build windows

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")

	pMessageBoxW         = user32.NewProc("MessageBoxW")
	pRegisterClassExW    = user32.NewProc("RegisterClassExW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	pAppendMenuW         = user32.NewProc("AppendMenuW")
	pTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	pDestroyMenu         = user32.NewProc("DestroyMenu")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	pPostMessageW        = user32.NewProc("PostMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pLoadIconW           = user32.NewProc("LoadIconW")
	pGetCursorPos        = user32.NewProc("GetCursorPos")
	pShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
	pGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
)

const (
	wmTray     = 0x0400 + 1    // WM_USER+1: our tray callback message
	wmOpenApp  = 0x8000 + 0x48 // WM_APP+0x48: "show the HotBoxTV window" (sent by a second HotBoxTV.exe)
	wmFallback = 0x8000 + 0x49 // WM_APP+0x49: WebView2 unavailable, open in the browser instead
	trayClass  = "HotBoxTVTray"
)

var (
	pFindWindowW               = user32.NewProc("FindWindowW")
	pGetWindowThreadProcessId  = user32.NewProc("GetWindowThreadProcessId")
	pAllowSetForegroundWindow  = user32.NewProc("AllowSetForegroundWindow")
	pSetProcessDpiAwarenessCtx = user32.NewProc("SetProcessDpiAwarenessContext")
	pSetProcessDPIAware        = user32.NewProc("SetProcessDPIAware")
	pCoInitializeEx            = syscall.NewLazyDLL("ole32.dll").NewProc("CoInitializeEx")
	trayHwnd                   uintptr
)

// focusRunning asks an already-running HotBoxTV.exe to show its window. False if none is found.
func focusRunning() bool {
	cls, _ := syscall.UTF16PtrFromString(trayClass)
	h, _, _ := pFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0)
	if h == 0 {
		return false
	}
	var pid uint32
	pGetWindowThreadProcessId.Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid != 0 {
		pAllowSetForegroundWindow.Call(uintptr(pid)) // let it come to the front
	}
	r, _, _ := pPostMessageW.Call(h, wmOpenApp, 0, 0)
	return r != 0
}

// watchParent ends this process when the app that started it (HOTBOX_PARENT_PID) exits, even if it crashed.
func watchParent() {
	pid, err := strconv.Atoi(os.Getenv("HOTBOX_PARENT_PID"))
	if err != nil || pid <= 0 {
		return
	}
	h, err := syscall.OpenProcess(0x00100000 /*SYNCHRONIZE*/, false, uint32(pid))
	if err != nil {
		os.Exit(0) // already gone
	}
	go func() {
		syscall.WaitForSingleObject(h, syscall.INFINITE)
		os.Exit(0)
	}()
}

// setDPIAware keeps the window sharp on high-DPI screens (the manifest says the same; this covers builds without it).
func setDPIAware() {
	if pSetProcessDpiAwarenessCtx.Find() == nil {
		if r, _, _ := pSetProcessDpiAwarenessCtx.Call(^uintptr(3)); r != 0 { // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 (-4)
			return
		}
	}
	if pSetProcessDPIAware.Find() == nil {
		pSetProcessDPIAware.Call()
	}
}

type wndClassEx struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct{ x, y int32 }

type msgStruct struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         [16]byte
	hBalloonIcon     uintptr
}

// showFatal shows a dialog instead of printing, since the Windows build has no console.
func showFatal(msg string) {
	t, _ := syscall.UTF16PtrFromString(msg)
	c, _ := syscall.UTF16PtrFromString("HotBoxTV On Demand")
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x10) // MB_OK | MB_ICONERROR
}

var (
	trayApp, trayLAN, trayData string
	trayNID                    notifyIconData
)

func removeTrayIcon() { pShellNotifyIconW.Call(2 /*NIM_DELETE*/, uintptr(unsafe.Pointer(&trayNID))) }

func appendItem(menu uintptr, flags uint32, id uintptr, text string) {
	t, _ := syscall.UTF16PtrFromString(text)
	pAppendMenuW.Call(menu, uintptr(flags), id, uintptr(unsafe.Pointer(t)))
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := pCreatePopupMenu.Call()
	appendItem(menu, 0, 1, "Open HotBoxTV") // MF_STRING
	if trayLAN != "" {
		appendItem(menu, 0, 2, "Copy address for TV / phone")
	}
	appendItem(menu, 0, 4, "Show import code for TV / phone")
	appendItem(menu, 0, 3, "Open data folder")
	pAppendMenuW.Call(menu, 0x800, 0, 0) // MF_SEPARATOR
	appendItem(menu, 0, 9, "Quit HotBoxTV")
	var pt point
	pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	pSetForegroundWindow.Call(hwnd) // so the menu closes when it loses focus
	pTrackPopupMenu.Call(menu, 0x0002 /*TPM_RIGHTBUTTON*/, uintptr(pt.x), uintptr(pt.y), 0, hwnd, 0)
	pPostMessageW.Call(hwnd, 0 /*WM_NULL*/, 0, 0)
	pDestroyMenu.Call(menu)
}

func trayCopy(s string) {
	if s == "" {
		return
	}
	c := exec.Command("cmd", "/c", "clip")
	c.Stdin = strings.NewReader(s)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	c.Run()
}

func showInfo(title, msg string) {
	t, _ := syscall.UTF16PtrFromString(msg)
	c, _ := syscall.UTF16PtrFromString(title)
	pMessageBoxW.Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x40) // MB_OK | MB_ICONINFORMATION
}

// trayShowCode asks this device's own server for a pairing code and shows it, so a TV/phone can import.
func trayShowCode() {
	resp, err := http.Post(trayApp+"/api/pair/code", "application/json", nil)
	if err != nil {
		showInfo("HotBoxTV", "Couldn't get an import code right now.")
		return
	}
	defer resp.Body.Close()
	var r struct{ Code, Address string }
	json.NewDecoder(resp.Body).Decode(&r)
	if r.Code == "" {
		showInfo("HotBoxTV", "Couldn't get an import code right now.")
		return
	}
	msg := "On your TV or phone, open HotBoxTV, choose \"Import from PC\", then enter this code:\n\n        " + r.Code + "\n\n"
	addr := r.Address
	if addr == "" {
		addr = trayLAN
	}
	if addr != "" {
		msg += "This PC:  " + strings.TrimPrefix(addr, "http://") + "\n"
	}
	msg += "The code works for about 10 minutes."
	showInfo("HotBoxTV — Import code", msg)
}

func trayWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmTray:
		switch uint32(lparam) & 0xffff {
		case 0x0203: // WM_LBUTTONDBLCLK
			showAppWindow()
		case 0x0205, 0x007B: // WM_RBUTTONUP, WM_CONTEXTMENU
			showTrayMenu(hwnd)
		}
	case 0x0111: // WM_COMMAND (menu selection)
		switch uint32(wparam) & 0xffff {
		case 1:
			showAppWindow()
		case 2:
			trayCopy(trayLAN)
		case 4:
			trayShowCode()
		case 3:
			exec.Command("explorer", trayData).Start()
		case 9:
			closeAppWindow()
			removeTrayIcon()
			os.Exit(0)
		}
	case wmOpenApp:
		showAppWindow()
	case wmFallback:
		webviewFallback()
	case 0x0002: // WM_DESTROY
		removeTrayIcon()
		pPostQuitMessage.Call(0)
	default:
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	return 0
}

// runTray opens the HotBoxTV window, shows a notification-area icon with a small menu and runs the
// Windows message loop. If the tray can't be created it still keeps the server alive.
func runTray(appURL, lanURL, dataDir string) {
	trayApp, trayLAN, trayData = appURL, lanURL, dataDir
	runtime.LockOSThread() // windows, the tray and WebView2 all live on this one UI thread
	setDPIAware()
	pCoInitializeEx.Call(0, 0x2) // COINIT_APARTMENTTHREADED: WebView2 needs an STA thread

	hInst, _, _ := pGetModuleHandleW.Call(0)
	className, _ := syscall.UTF16PtrFromString(trayClass)
	wc := wndClassEx{
		cbSize:        uint32(unsafe.Sizeof(wndClassEx{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		lpszClassName: className,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	wname, _ := syscall.UTF16PtrFromString("HotBoxTV")
	hwnd, _, _ := pCreateWindowExW.Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(wname)), 0, 0, 0, 0, 0, 0, 0, hInst, 0)
	trayHwnd = hwnd

	showAppWindow() // the HotBoxTV window (WebView2), opened at startup

	if hwnd != 0 {
		addTrayIcon(hwnd, appIcon())
	}
	// Message loop: drives the tray, the app window and WebView2. Without a tray it still keeps the server running.
	var m msgStruct
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	select {} // the loop only ends if the tray window is destroyed: keep serving
}

// appIcon is the HotBox icon embedded in the exe (icon group 1), else the generic one.
func appIcon() uintptr {
	hInst, _, _ := pGetModuleHandleW.Call(0)
	hIcon, _, _ := pLoadIconW.Call(hInst, 1)
	if hIcon == 0 {
		hIcon, _, _ = pLoadIconW.Call(0, 32512) // IDI_APPLICATION
	}
	return hIcon
}

func addTrayIcon(hwnd, hIcon uintptr) {
	trayNID = notifyIconData{
		cbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		hWnd:             hwnd,
		uID:              1,
		uFlags:           0x1 | 0x2 | 0x4, // NIF_MESSAGE | NIF_ICON | NIF_TIP
		uCallbackMessage: wmTray,
		hIcon:            hIcon,
	}
	if tip, err := syscall.UTF16FromString("HotBoxTV On Demand"); err == nil {
		copy(trayNID.szTip[:], tip)
	}
	pShellNotifyIconW.Call(0 /*NIM_ADD*/, uintptr(unsafe.Pointer(&trayNID)))
}
