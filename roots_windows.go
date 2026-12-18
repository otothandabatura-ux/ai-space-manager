//go:build windows

package main

import (
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procGetDriveType = kernel32.NewProc("GetDriveTypeW")
)

const driveFixed = 3

// defaultScanRoots returns the root of every local fixed disk (C:\, D:\, ...).
// Removable and network drives are intentionally left out so the default scan
// stays fast and does not touch devices that may disappear mid-scan.
func defaultScanRoots() []string {
	var roots []string
	for letter := 'A'; letter <= 'Z'; letter++ {
		root := string(letter) + `:\`
		pathPtr, err := syscall.UTF16PtrFromString(root)
		if err != nil {
			continue
		}
		driveType, _, _ := procGetDriveType.Call(uintptr(unsafe.Pointer(pathPtr)))
		if driveType != driveFixed {
			continue
		}
		if info, err := os.Stat(root); err == nil && info.IsDir() {
			roots = append(roots, root)
		}
	}
	return roots
}
