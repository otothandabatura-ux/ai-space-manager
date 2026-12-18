package main

import (
	"testing"
	"time"
)

func TestBrowserURLAllowed(t *testing.T) {
	allowed := []string{
		"http://127.0.0.1:17890/",
		"http://127.0.0.1:1/",
	}
	for _, url := range allowed {
		if !browserURLAllowed(url) {
			t.Fatalf("expected allowed URL %q", url)
		}
	}
	rejected := []string{
		"",
		"https://127.0.0.1:17890/",
		"http://127.0.0.1.evil:17890/",
		"http://localhost:17890/",
		"http://example.com/",
		"file:///C:/Windows/System32/calc.exe",
		"cmd.exe",
		"javascript:alert(1)",
	}
	for _, url := range rejected {
		if browserURLAllowed(url) {
			t.Fatalf("expected rejected URL %q", url)
		}
	}
}

func TestOpenSystemBrowserRejectsNonLoopbackURLs(t *testing.T) {
	for _, url := range []string{
		"https://example.com/",
		"file:///C:/Windows/System32/calc.exe",
		"cmd.exe",
		"http://127.0.0.1.evil:1234/",
		"https://127.0.0.1:1234/",
	} {
		if err := openSystemBrowser(url); err == nil {
			t.Fatalf("openSystemBrowser(%q) should fail", url)
		}
	}
}

func TestDialogHelpersRespectNoDialog(t *testing.T) {
	t.Setenv("AI_WORK_MANAGER_NO_DIALOG", "1")
	started := time.Now()
	if askConfirmDialog("test", "must return immediately") {
		t.Fatal("askConfirmDialog should return false when AI_WORK_MANAGER_NO_DIALOG=1")
	}
	showBrowserRunningDialog("http://127.0.0.1:12345/")
	showFatalDialog("must return immediately")
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("dialog helpers blocked for %s with AI_WORK_MANAGER_NO_DIALOG=1", elapsed)
	}
}
