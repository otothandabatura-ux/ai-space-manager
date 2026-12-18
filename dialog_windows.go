//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func showFatalDialog(message string) {
	if os.Getenv("AI_WORK_MANAGER_NO_DIALOG") == "1" {
		return
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}
	title, err := syscall.UTF16PtrFromString(appName)
	if err != nil {
		return
	}
	// MB_OK | MB_ICONERROR
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x10)
}

func askConfirmDialog(title, message string) bool {
	if os.Getenv("AI_WORK_MANAGER_NO_DIALOG") == "1" {
		return false
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return false
	}
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return false
	}
	// MB_YESNO | MB_ICONQUESTION
	result, _, _ := messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(titlePtr)), 0x24)
	return result == 6 // IDYES
}

func showBrowserRunningDialog(url string) {
	if os.Getenv("AI_WORK_MANAGER_NO_DIALOG") == "1" {
		return
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	message := fmt.Sprintf("%s 已在默认浏览器中打开：\n%s\n\n使用完成后，请点击「确定」或关闭此窗口以停止本地服务并退出程序。", appName, url)
	text, err := syscall.UTF16PtrFromString(message)
	if err != nil {
		return
	}
	title, err := syscall.UTF16PtrFromString(appName)
	if err != nil {
		return
	}
	// MB_OK | MB_ICONINFORMATION
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(text)), uintptr(unsafe.Pointer(title)), 0x40)
}

func openSystemBrowser(url string) error {
	if !browserURLAllowed(url) {
		return fmt.Errorf("拒绝打开非本地管理地址：%q", url)
	}
	verb, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := syscall.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	shell32 := syscall.NewLazyDLL("shell32.dll")
	shellExecute := shell32.NewProc("ShellExecuteW")
	// SW_SHOWNORMAL = 1
	result, _, callErr := shellExecute.Call(0, uintptr(unsafe.Pointer(verb)), uintptr(unsafe.Pointer(target)), 0, 0, 1)
	if result <= 32 {
		return fmt.Errorf("无法打开系统默认浏览器（ShellExecuteW=%d: %v）", result, callErr)
	}
	return nil
}
