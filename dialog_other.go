//go:build !windows

package main

import "errors"

func showFatalDialog(string) {}

func askConfirmDialog(string, string) bool { return false }

func showBrowserRunningDialog(string) {}

func openSystemBrowser(string) error {
	return errors.New("当前构建仅支持 Windows 默认浏览器模式")
}
