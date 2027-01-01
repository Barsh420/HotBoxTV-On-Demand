//go:build !windows

package main

// Elsewhere (Linux server, Android, LG TV) the browser player is used; mpv here only serves the tests
// (HOTBOX_MPV pointing at an mpv binary or a stand-in).

import (
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
)

const isWindows = false

func playerSupported() bool                              { return os.Getenv("HOTBOX_MPV") != "" }
func appWindowHandle() uintptr                           { return 0 }
func raiseMpvWindow(uintptr)                             {}
func setWindowFullscreen(uintptr, bool)                  {}
func mpvCanDownload() bool                               { return false }
func downloadMpv(func(int)) error                        { return errors.New("not available") }
func mpvIPCPath() string                                 { return filepath.Join(os.TempDir(), "hotbox-mpv-"+randHex(6)+".sock") }
func dialMpvIPC(path string) (io.ReadWriteCloser, error) { return net.Dial("unix", path) }
