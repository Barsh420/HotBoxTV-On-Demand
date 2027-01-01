//go:build windows

package main

// Windows side of the HotBoxTV player: finding the HotBoxTV window (the single-exe app or the Electron app),
// putting mpv's video on top and giving it the keyboard, fullscreen for the window, mpv's IPC pipe, and the
// one-time download of mpv (official Windows build by shinchiro, 7-Zip's 7zr.exe to unpack it, both
// checked against the SHA-256 digests GitHub publishes for release files).

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const isWindows = true

var (
	u32                    = syscall.NewLazyDLL("user32.dll")
	k32                    = syscall.NewLazyDLL("kernel32.dll")
	pEnumWindows           = u32.NewProc("EnumWindows")
	pEnumChildWindows      = u32.NewProc("EnumChildWindows")
	pGetClassNameW         = u32.NewProc("GetClassNameW")
	pGetWindowTextW        = u32.NewProc("GetWindowTextW")
	pIsWindowVisible       = u32.NewProc("IsWindowVisible")
	pSetWindowPosP         = u32.NewProc("SetWindowPos")
	pSetFocusP             = u32.NewProc("SetFocus")
	pAttachThreadInput     = u32.NewProc("AttachThreadInput")
	pGetWindowThreadProcId = u32.NewProc("GetWindowThreadProcessId")
	pGetForegroundWindowP  = u32.NewProc("GetForegroundWindow")
	pGetCurrentThreadId    = k32.NewProc("GetCurrentThreadId")
	pGetWindowLongPtrP     = u32.NewProc("GetWindowLongPtrW")
	pSetWindowLongPtrP     = u32.NewProc("SetWindowLongPtrW")
	pGetWindowPlacementP   = u32.NewProc("GetWindowPlacement")
	pSetWindowPlacementP   = u32.NewProc("SetWindowPlacement")
	pMonitorFromWindowP    = u32.NewProc("MonitorFromWindow")
	pGetMonitorInfoWP      = u32.NewProc("GetMonitorInfoW")
	findTitle              = "HotBoxTV On Demand"
	foundWin               uintptr
	enumTopCb              = syscall.NewCallback(enumTop)
	enumChildCb            = syscall.NewCallback(enumChild)
	childFound             uintptr
	plFSStyle              uintptr
	plFSPlace              [11]uint32 // WINDOWPLACEMENT (44 bytes)
)

func playerSupported() bool { return runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" }

func winText(h uintptr, proc *syscall.LazyProc) string {
	buf := make([]uint16, 256)
	n, _, _ := proc.Call(h, uintptr(unsafe.Pointer(&buf[0])), 256)
	return syscall.UTF16ToString(buf[:n])
}

func enumTop(h, _ uintptr) uintptr {
	if v, _, _ := pIsWindowVisible.Call(h); v == 0 {
		return 1
	}
	if winText(h, pGetWindowTextW) != findTitle {
		return 1
	}
	cls := winText(h, pGetClassNameW)
	if cls == "HotBoxTVWindow" || strings.HasPrefix(cls, "Chrome_WidgetWin") {
		foundWin = h
		return 0
	}
	return 1
}

// appWindowHandle finds the HotBoxTV window: this exe's own (WebView2) window, or the Electron app's.
func appWindowHandle() uintptr {
	if appWnd != 0 {
		return appWnd
	}
	foundWin = 0
	pEnumWindows.Call(enumTopCb, 0)
	return foundWin
}

func enumChild(h, _ uintptr) uintptr {
	if winText(h, pGetClassNameW) == "mpv" {
		childFound = h
		return 0
	}
	return 1
}

// raiseMpvWindow puts mpv's video window above the page and gives it the keyboard.
func raiseMpvWindow(parent uintptr) {
	if parent == 0 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for i := 0; i < 60; i++ {
		childFound = 0
		pEnumChildWindows.Call(parent, enumChildCb, 0)
		if childFound != 0 {
			child := childFound
			pSetWindowPosP.Call(child, 0 /*HWND_TOP*/, 0, 0, 0, 0, 0x0001|0x0002|0x0040) // NOSIZE|NOMOVE|SHOWWINDOW
			focusWindow(child)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func focusWindow(child uintptr) {
	cur, _, _ := pGetCurrentThreadId.Call()
	ct, _, _ := pGetWindowThreadProcId.Call(child, 0)
	fg, _, _ := pGetForegroundWindowP.Call()
	ft, _, _ := pGetWindowThreadProcId.Call(fg, 0)
	if ft != 0 && ft != ct {
		pAttachThreadInput.Call(ct, ft, 1)
		defer pAttachThreadInput.Call(ct, ft, 0)
	}
	if ct != cur {
		pAttachThreadInput.Call(cur, ct, 1)
		defer pAttachThreadInput.Call(cur, ct, 0)
	}
	pSetFocusP.Call(child)
}

// setWindowFullscreen makes the HotBoxTV window fill its monitor (mpv follows it), or restores it.
func setWindowFullscreen(h uintptr, on bool) {
	if h == 0 {
		return
	}
	const gwlStyle = ^uintptr(15)
	if on {
		plFSPlace[0] = 44
		pGetWindowPlacementP.Call(h, uintptr(unsafe.Pointer(&plFSPlace[0])))
		plFSStyle, _, _ = pGetWindowLongPtrP.Call(h, gwlStyle)
		pSetWindowLongPtrP.Call(h, gwlStyle, plFSStyle&^0x00CF0000)
		mon, _, _ := pMonitorFromWindowP.Call(h, 2)
		var mi [10]int32
		mi[0] = 40
		pGetMonitorInfoWP.Call(mon, uintptr(unsafe.Pointer(&mi[0])))
		pSetWindowPosP.Call(h, 0, uintptr(mi[1]), uintptr(mi[2]), uintptr(mi[3]-mi[1]), uintptr(mi[4]-mi[2]), 0x0200|0x0020|0x0040)
	} else if plFSStyle != 0 {
		pSetWindowLongPtrP.Call(h, gwlStyle, plFSStyle)
		pSetWindowPlacementP.Call(h, uintptr(unsafe.Pointer(&plFSPlace[0])))
		pSetWindowPosP.Call(h, 0, 0, 0, 0, 0, 0x0001|0x0002|0x0004|0x0200|0x0020)
	}
}

func mpvIPCPath() string { return `\\.\pipe\hotbox-mpv-` + randHex(6) }

func dialMpvIPC(path string) (io.ReadWriteCloser, error) {
	return os.OpenFile(path, os.O_RDWR, 0)
}

// ---------- one-time download ----------

func mpvCanDownload() bool { return runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" }

type ghRelease struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

var ghClient = &http.Client{Timeout: 30 * time.Minute}

func ghLatest(repo string) (*ghRelease, error) {
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/"+repo+"/releases/latest", nil)
	req.Header.Set("User-Agent", "HotBoxTV")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := ghClient.Do(req)
	if err != nil {
		return nil, errors.New("Couldn't reach GitHub. Check the internet connection.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub answered %d. Try again in a while.", resp.StatusCode)
	}
	var r ghRelease
	if json.NewDecoder(resp.Body).Decode(&r) != nil {
		return nil, errors.New("Unexpected answer from GitHub.")
	}
	return &r, nil
}

// ghFetch downloads a release file and checks it against GitHub's published SHA-256 digest.
func ghFetch(url, digest, dst string, progress func(int64)) error {
	want := strings.TrimPrefix(strings.ToLower(digest), "sha256:")
	if len(want) != 64 {
		return errors.New("No checksum was published for the download, so it wasn't used.")
	}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "HotBoxTV")
	resp, err := ghClient.Do(req)
	if err != nil {
		return errors.New("The download failed. Check the internet connection.")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("The download failed (HTTP %d).", resp.StatusCode)
	}
	f, err := os.Create(dst + ".part")
	if err != nil {
		return errors.New("Couldn't save the download.")
	}
	h := sha256.New()
	var n int64
	buf := make([]byte, 256*1024)
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			f.Write(buf[:k])
			h.Write(buf[:k])
			n += int64(k)
			if progress != nil {
				progress(n)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(dst + ".part")
			return errors.New("The download was interrupted. Try again.")
		}
	}
	f.Close()
	if hex.EncodeToString(h.Sum(nil)) != want {
		os.Remove(dst + ".part")
		return errors.New("The download failed its security check, so it wasn't used.")
	}
	os.Remove(dst)
	return os.Rename(dst+".part", dst)
}

func downloadMpv(progress func(int)) error {
	dir := toolsDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return errors.New("Couldn't create " + dir)
	}
	// 7-Zip's stand-alone extractor (mpv's Windows builds are .7z)
	sz := filepath.Join(dir, "7zr.exe")
	if !fileOK(sz) {
		rel, err := ghLatest("ip7z/7zip")
		if err != nil {
			return err
		}
		ok := false
		for _, a := range rel.Assets {
			if a.Name == "7zr.exe" {
				if err := ghFetch(a.URL, a.Digest, sz, nil); err != nil {
					return err
				}
				ok = true
			}
		}
		if !ok {
			return errors.New("7-Zip's extractor wasn't found in its latest release.")
		}
	}
	rel, err := ghLatest("shinchiro/mpv-winbuild-cmake")
	if err != nil {
		return err
	}
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	re := regexp.MustCompile(`^mpv-` + arch + `-\d{8}-git-[0-9a-f]+\.7z$`)
	for _, a := range rel.Assets {
		if !re.MatchString(a.Name) {
			continue
		}
		arc := filepath.Join(dir, a.Name)
		total := a.Size
		if err := ghFetch(a.URL, a.Digest, arc, func(n int64) {
			if total > 0 {
				progress(int(n * 95 / total))
			}
		}); err != nil {
			return err
		}
		defer os.Remove(arc)
		tmp := filepath.Join(dir, "mpv.new")
		os.RemoveAll(tmp)
		cmd := exec.Command(sz, "x", "-y", "-o"+tmp, arc)
		hideConsole(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			os.RemoveAll(tmp)
			return fmt.Errorf("Couldn't unpack the player: %s", strings.TrimSpace(string(out)))
		}
		var found string
		filepath.Walk(tmp, func(p string, fi os.FileInfo, err error) error {
			if err == nil && !fi.IsDir() && strings.EqualFold(fi.Name(), "mpv.exe") && found == "" {
				found = filepath.Dir(p)
			}
			return nil
		})
		if found == "" {
			os.RemoveAll(tmp)
			return errors.New("mpv.exe wasn't in the download.")
		}
		final := filepath.Join(dir, "mpv")
		os.RemoveAll(final)
		if err := os.Rename(found, final); err != nil {
			os.RemoveAll(tmp)
			return errors.New("Couldn't install the player (is it open?).")
		}
		os.RemoveAll(tmp)
		progress(100)
		return nil
	}
	return errors.New("No Windows build of mpv was found in its latest release.")
}
