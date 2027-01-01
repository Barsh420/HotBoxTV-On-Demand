//go:build !windows

package main

import "syscall"

// freeBytes on Android / Linux. Drive letters don't exist here, so only the app's own data folder is offered.
func freeBytes(root string) int64 {
	if root == "" || root == `\` || (len(root) >= 2 && root[1] == ':') {
		root = dataDir
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(root, &st); err != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
