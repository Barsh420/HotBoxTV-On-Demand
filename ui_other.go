//go:build !windows

package main

import "fmt"

func showFatal(msg string) { fmt.Println("\n  ERROR: " + msg) }

// runTray has no tray on non-Windows (headless server builds); just keep the process alive.
func runTray(appURL, lanURL, dataDir string) { select {} }

// focusRunning: only the Windows app has a window to bring forward.
func focusRunning() bool { return false }

// watchParent: only used by the Windows Electron app.
func watchParent() {}
