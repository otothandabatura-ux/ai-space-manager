//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

const fileAttributeReparsePoint = 0x400

func isReparsePoint(path string) bool {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	attrs, _, _ := syscall.NewLazyDLL("kernel32.dll").NewProc("GetFileAttributesW").Call(uintptr(unsafe.Pointer(ptr)))
	if attrs == uintptr(0xffffffff) {
		return false
	}
	return attrs&fileAttributeReparsePoint != 0
}
