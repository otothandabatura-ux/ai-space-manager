package main

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLocalRequestGuard(t *testing.T) {
	app, err := NewApp(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(app.Routes(fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")},
	}))
	defer server.Close()

	do := func(client *http.Client, method, target, body string, headers map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, target, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for key, value := range headers {
			if key == "Host" {
				req.Host = value
			} else {
				req.Header.Set(key, value)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	if resp := do(server.Client(), http.MethodGet, server.URL+"/api/state", "", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthenticated state status = %d", resp.StatusCode)
	}
	if resp := do(server.Client(), http.MethodGet, server.URL+"/api/state", "", map[string]string{tokenHeaderName: "wrong"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong token status = %d", resp.StatusCode)
	}
	if resp := do(server.Client(), http.MethodGet, server.URL+"/api/state", "", map[string]string{tokenHeaderName: app.sessionToken}); resp.StatusCode != http.StatusOK {
		t.Fatalf("token state status = %d", resp.StatusCode)
	}
	if resp := do(server.Client(), http.MethodGet, server.URL+"/api/state", "", map[string]string{tokenHeaderName: app.sessionToken, "Host": "evil.example:17890"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil host status = %d", resp.StatusCode)
	}
	if resp := do(server.Client(), http.MethodGet, server.URL+"/api/state", "", map[string]string{tokenHeaderName: app.sessionToken, "Origin": "http://evil.example"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil origin status = %d", resp.StatusCode)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jarClient := &http.Client{Jar: jar, Transport: server.Client().Transport}
	rootResp := do(jarClient, http.MethodGet, server.URL+"/", "", nil)
	rootResp.Body.Close()
	if rootResp.StatusCode != http.StatusOK {
		t.Fatalf("root status = %d", rootResp.StatusCode)
	}
	var tokenCookie *http.Cookie
	for _, cookie := range rootResp.Cookies() {
		if cookie.Name == tokenCookieName {
			tokenCookie = cookie
		}
	}
	if tokenCookie == nil || !tokenCookie.HttpOnly || tokenCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("token cookie not secured: %+v", tokenCookie)
	}
	stateResp := do(jarClient, http.MethodGet, server.URL+"/api/state", "", nil)
	stateResp.Body.Close()
	if stateResp.StatusCode != http.StatusOK {
		t.Fatalf("cookie state status = %d", stateResp.StatusCode)
	}
	sameOrigin := do(jarClient, http.MethodGet, server.URL+"/api/state", "", map[string]string{"Origin": server.URL})
	sameOrigin.Body.Close()
	if sameOrigin.StatusCode != http.StatusOK {
		t.Fatalf("same origin status = %d", sameOrigin.StatusCode)
	}
}

func TestIsReparsePointInvalidPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("windows-only syscall check")
	}
	if isReparsePoint(filepath.Join(t.TempDir(), "missing-path")) {
		t.Fatal("missing path must not be treated as a reparse point")
	}
}

func TestReadFileLimited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "too-big.bin")
	if err := os.WriteFile(path, make([]byte, 64), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readFileLimited(path, 32); err == nil || !strings.Contains(err.Error(), "超过大小限制") {
		t.Fatalf("expected size limit error, got %v", err)
	}
	raw, err := readFileLimited(path, 64)
	if err != nil || len(raw) != 64 {
		t.Fatalf("exact limit read failed: len=%d err=%v", len(raw), err)
	}
}
