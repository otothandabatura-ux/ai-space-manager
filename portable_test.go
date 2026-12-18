package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/klauspost/compress/zstd"
)

func TestNormalizeRoots(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "note.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	roots, errs := normalizeRoots([]string{root, nested, file, filepath.Join(root, "missing"), root})
	if len(roots) != 1 || !strings.EqualFold(roots[0], root) {
		t.Fatalf("roots = %#v, want only %s", roots, root)
	}
	if len(errs) != 2 {
		t.Fatalf("errs = %#v, want 2 errors", errs)
	}
}

func TestClassifyDir(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("# agent"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "package.json"), []byte(`{"dependencies":{"openai":"^4.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}

	info, ok := classifyDir(project, map[string]string{project: "Alpha Workspace"})
	if !ok || !info.isGit {
		t.Fatalf("classifyDir ok=%v isGit=%v", ok, info.isGit)
	}
	for _, want := range []string{"dsh", "ai-sdk", "agent"} {
		if !containsString(info.tags, want) {
			t.Errorf("tags %#v missing %q", info.tags, want)
		}
	}
}

func TestParseDSHSession(t *testing.T) {
	dsh := t.TempDir()
	t.Setenv("DSH_HOME", dsh)
	sessionDir := filepath.Join(dsh, "sessions", "ws", "session-test")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	enc, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UnixMilli()
	events := []string{
		`{"type":"session","time":` + itoa(now-3000) + `,"data":{"id":"session-test","cwd":"C:\\Work"}}`,
		`{"type":"session/title","time":` + itoa(now-2500) + `,"data":{"title":"Test Session"}}`,
		`{"type":"user/message","time":` + itoa(now-2000) + `,"data":{"content":[{"type":"text","text":"hello"}]}}`,
		`{"type":"user/message","time":` + itoa(now-1500) + `,"data":{"message":{"content":[{"type":"text","text":"<system-reminder>ignore</system-reminder>"}]}}}`,
		`{"type":"assistant/message","time":` + itoa(now-1000) + `,"data":{}}`,
	}
	if _, err := enc.Write([]byte(strings.Join(events, "\n") + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "session.v4.jsonl.zstd"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	sessions := parseDSHSessions(now)
	if len(sessions) != 1 {
		t.Fatalf("sessions = %#v", sessions)
	}
	s := sessions[0]
	if s.Title != "Test Session" || s.HumanMessages != 1 || s.Messages != 2 || s.FirstPrompt != "hello" {
		t.Fatalf("unexpected session: %+v", s)
	}
	if s.Workspace != `C:\Work` {
		t.Fatalf("workspace = %q", s.Workspace)
	}
}

func TestScanAndHTTPHandlers(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "beta")
	if err := os.MkdirAll(filepath.Join(project, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "requirements.txt"), []byte("openai==1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DSH_HOME", t.TempDir())

	app, err := NewApp(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.StartScan([]string{root}); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		state := app.State()
		if state.Scan.State == "done" || state.Scan.State == "error" {
			if state.Scan.State != "done" {
				t.Fatalf("scan failed: %s", state.Scan.Error)
			}
			if state.Data == nil || len(state.Data.Projects) != 1 {
				t.Fatalf("unexpected scan data: %+v", state.Data)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan timed out: %+v", state.Scan)
		}
		time.Sleep(20 * time.Millisecond)
	}

	public := fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")},
		"app.js":     &fstest.MapFile{Data: []byte("console.log('ok')")},
	}
	server := httptest.NewServer(app.Routes(public))
	defer server.Close()

	reqState, err := http.NewRequest(http.MethodGet, server.URL+"/api/state", nil)
	if err != nil {
		t.Fatal(err)
	}
	reqState.Header.Set(tokenHeaderName, app.sessionToken)
	resp, err := http.DefaultClient.Do(reqState)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("state status = %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	var state StateResponse
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	if state.App.Mode != "local-manager" || state.Data == nil || state.Data.Stats.ProjectCount != 1 {
		t.Fatalf("unexpected state: %+v", state)
	}

	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/scan", strings.NewReader(`{"roots":["Z:\\definitely-missing-awm"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tokenHeaderName, app.sessionToken)
	resp2, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid root status = %d", resp2.StatusCode)
	}

	req3, err := http.NewRequest(http.MethodPost, server.URL+"/api/scan/cancel", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req3.Header.Set("Content-Type", "application/json")
	req3.Header.Set(tokenHeaderName, app.sessionToken)
	resp3, err := http.DefaultClient.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusConflict {
		t.Fatalf("cancel idle status = %d", resp3.StatusCode)
	}

	req4, err := http.NewRequest(http.MethodPost, server.URL+"/api/scan", strings.NewReader(`{"roots":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	req4.Header.Set("Content-Type", "text/plain")
	req4.Header.Set(tokenHeaderName, app.sessionToken)
	resp4, err := http.DefaultClient.Do(req4)
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("non-json status = %d", resp4.StatusCode)
	}
}

func itoa(value int64) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func TestDetectProjectsWithContext(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "p", "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	projects := detectProjects(context.Background(), root, map[string]string{}, time.Now().UnixMilli())
	if len(projects) != 1 {
		t.Fatalf("projects = %#v", projects)
	}
}

func TestNewAppAutoUsesLocalDisks(t *testing.T) {
	raw := defaultScanRoots()
	expected, errs := normalizeRoots(raw)
	if len(raw) == 0 || len(expected) == 0 {
		t.Skip("no local fixed drive available on this platform")
	}
	if len(errs) > 0 {
		t.Fatalf("default roots errors = %#v", errs)
	}
	app, err := NewApp(t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	roots := app.ConfigRoots()
	if !rootsEqual(roots, expected) {
		t.Fatalf("roots = %#v, want %#v", roots, expected)
	}
	for _, root := range roots {
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			t.Fatalf("root %q is not an accessible directory: %v", root, err)
		}
	}
}
