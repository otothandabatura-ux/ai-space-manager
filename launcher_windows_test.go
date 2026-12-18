//go:build windows

package main

import (
	"errors"
	"testing"
)

func newFinishedUIProcess() *uiProcess {
	ch := make(chan error, 1)
	ch <- nil
	return &uiProcess{done: ch}
}

func TestLaunchUIFallbackDecision(t *testing.T) {
	originalWebView := webViewLauncher
	originalBrowser := browserLauncher
	originalConfirm := fallbackConfirm
	defer func() {
		webViewLauncher = originalWebView
		browserLauncher = originalBrowser
		fallbackConfirm = originalConfirm
	}()

	t.Run("prefer browser", func(t *testing.T) {
		browserCalled := ""
		webViewLauncher = func(string, string) (*uiProcess, error) {
			t.Fatal("webview launcher should not be called with --browser")
			return nil, nil
		}
		browserLauncher = func(url string) (*uiProcess, error) {
			browserCalled = url
			return newFinishedUIProcess(), nil
		}
		fallbackConfirm = func(string, string) bool {
			t.Fatal("confirmation should not be shown with --browser")
			return false
		}
		if _, err := launchUI("http://127.0.0.1:1234/", t.TempDir(), true); err != nil {
			t.Fatalf("launchUI returned error: %v", err)
		}
		if browserCalled != "http://127.0.0.1:1234/" {
			t.Fatalf("browser launcher got %q", browserCalled)
		}
	})

	t.Run("missing webview without dialog", func(t *testing.T) {
		t.Setenv("AI_WORK_MANAGER_NO_DIALOG", "1")
		webViewLauncher = func(string, string) (*uiProcess, error) {
			return nil, errWebView2Missing
		}
		browserLauncher = func(string) (*uiProcess, error) {
			t.Fatal("browser launcher should not be called when dialogs are disabled")
			return nil, nil
		}
		fallbackConfirm = func(string, string) bool {
			t.Fatal("confirmation should not be shown when dialogs are disabled")
			return false
		}
		_, err := launchUI("http://127.0.0.1:1234/", t.TempDir(), false)
		if !errors.Is(err, errWebView2Missing) {
			t.Fatalf("expected sentinel WebView2 error, got %v", err)
		}
	})

	t.Run("missing webview user declines", func(t *testing.T) {
		t.Setenv("AI_WORK_MANAGER_NO_DIALOG", "0")
		webViewLauncher = func(string, string) (*uiProcess, error) {
			return nil, errWebView2Missing
		}
		browserLauncher = func(string) (*uiProcess, error) {
			t.Fatal("browser launcher should not be called when user declines")
			return nil, nil
		}
		confirmCalled := false
		fallbackConfirm = func(string, string) bool {
			confirmCalled = true
			return false
		}
		_, err := launchUI("http://127.0.0.1:1234/", t.TempDir(), false)
		if !confirmCalled {
			t.Fatal("confirmation was not shown")
		}
		var handled *dialogHandledError
		if !errors.As(err, &handled) || !errors.Is(err, errWebView2Missing) {
			t.Fatalf("expected dialogHandledError wrapping WebView2 error, got %v", err)
		}
	})

	t.Run("missing webview user accepts", func(t *testing.T) {
		t.Setenv("AI_WORK_MANAGER_NO_DIALOG", "0")
		webViewLauncher = func(string, string) (*uiProcess, error) {
			return nil, errWebView2Missing
		}
		browserCalled := false
		browserLauncher = func(string) (*uiProcess, error) {
			browserCalled = true
			return newFinishedUIProcess(), nil
		}
		fallbackConfirm = func(string, string) bool { return true }
		if _, err := launchUI("http://127.0.0.1:1234/", t.TempDir(), false); err != nil {
			t.Fatalf("launchUI returned error: %v", err)
		}
		if !browserCalled {
			t.Fatal("browser launcher was not called after confirmation")
		}
	})

	t.Run("other webview error is returned", func(t *testing.T) {
		boom := errors.New("boom")
		webViewLauncher = func(string, string) (*uiProcess, error) {
			return nil, boom
		}
		browserLauncher = func(string) (*uiProcess, error) {
			t.Fatal("browser launcher should not be called for unrelated errors")
			return nil, nil
		}
		fallbackConfirm = func(string, string) bool {
			t.Fatal("confirmation should not be shown for unrelated errors")
			return false
		}
		if _, err := launchUI("http://127.0.0.1:1234/", t.TempDir(), false); !errors.Is(err, boom) {
			t.Fatalf("expected original error, got %v", err)
		}
	})
}
