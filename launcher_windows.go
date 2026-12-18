//go:build windows

package main

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jchv/go-webview2"
)

type uiProcess struct {
	done <-chan error
}

func (u *uiProcess) Wait() error {
	return <-u.done
}

var errWebView2Missing = errors.New("未检测到 Microsoft Edge WebView2 Runtime，无法打开独立应用窗口")

// These indirections keep the fallback decision testable without opening a
// real browser or needing a machine without WebView2.
var (
	webViewLauncher = launchWebViewUI
	browserLauncher = launchBrowserUI
	fallbackConfirm = askConfirmDialog
)

// launchUI starts a native top-level window with an embedded WebView2 control.
// WebView2 runs on its own OS thread because the Win32 message loop must stay
// on the thread that created the window.
func launchUI(url, dataDir string, preferBrowser bool) (*uiProcess, error) {
	if preferBrowser {
		return browserLauncher(url)
	}
	ui, err := webViewLauncher(url, dataDir)
	if err == nil {
		return ui, nil
	}
	if !errors.Is(err, errWebView2Missing) {
		return nil, err
	}
	if os.Getenv("AI_WORK_MANAGER_NO_DIALOG") == "1" {
		return nil, err
	}
	message := err.Error() + "\n是否改用系统默认浏览器打开？（选择「否」将退出程序）"
	if !fallbackConfirm(appName, message) {
		return nil, &dialogHandledError{err: err}
	}
	return browserLauncher(url)
}

func launchWebViewUI(url, dataDir string) (*uiProcess, error) {
	ready := make(chan error, 1)
	done := make(chan error, 1)

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		w := webview2.NewWithOptions(webview2.WebViewOptions{
			Debug:     false,
			AutoFocus: true,
			DataPath:  filepath.Join(dataDir, "webview2"),
			WindowOptions: webview2.WindowOptions{
				Title:  appName,
				Width:  1320,
				Height: 900,
				Center: true,
			},
		})
		if w == nil {
			ready <- errWebView2Missing
			done <- errWebView2Missing
			return
		}
		defer w.Destroy()

		w.SetTitle(appName + " · 本地 AI 空间")
		w.Navigate(url)
		ready <- nil
		w.Run()
		done <- nil
	}()

	if err := <-ready; err != nil {
		return nil, err
	}
	return &uiProcess{done: done}, nil
}

func launchBrowserUI(url string) (*uiProcess, error) {
	if err := openSystemBrowser(url); err != nil {
		return nil, err
	}
	log.Printf("UI mode: browser fallback (URL: %s)", url)
	done := make(chan error, 1)
	go func() {
		showBrowserRunningDialog(url)
		done <- nil
	}()
	return &uiProcess{done: done}, nil
}
