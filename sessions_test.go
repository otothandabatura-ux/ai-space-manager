package main

import (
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
)

func writeSessionLines(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkBuddySessionAdapter(t *testing.T) {
	now := time.Now().UnixMilli()
	root := t.TempDir()
	projects := filepath.Join(root, "projects")
	workspace := filepath.Join(projects, "d-AI Work-Workbuddy Work")
	file := filepath.Join(workspace, "session-a.jsonl")
	writeSessionLines(t, file,
		`{"type":"session-meta","id":"meta-1","sessionId":"session-a","timestamp":`+itoa(now-3*86400000)+`}`,
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"<system-reminder>ignore</system-reminder><user_query>清理项目</user_query>"}],"timestamp":`+itoa(now-2*86400000)+`,"cwd":"D:\\AI Work"}`,
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"好的"}],"timestamp":`+itoa(now-3600000)+`}`,
		`{"type":"message","role":"function","content":[],"timestamp":`+itoa(now-1800000)+`}`,
		`{"type":"ai-title","aiTitle":"清理测试会话","timestamp":`+itoa(now-1800000)+`}`,
	)
	// WorkBuddy sidecars and hidden files must be ignored.
	writeSessionLines(t, filepath.Join(workspace, ".file-rollback.ndjson"), `{"type":"user","content":"rollback"}`)
	writeSessionLines(t, filepath.Join(workspace, ".acp-session.json"), `{}`)
	if err := os.WriteFile(filepath.Join(workspace, "empty.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "broken.jsonl"), []byte("{not-json\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	adapter := newWorkBuddySessionAdapter(projects, "workbuddy", "WorkBuddy", "workbuddy:")
	sessions, err := adapter.Scan(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 {
		t.Fatalf("expected 3 jsonl sessions, got %d: %+v", len(sessions), sessions)
	}
	var found *Session
	for i := range sessions {
		if sessions[i].ID == "workbuddy:session-a" {
			found = &sessions[i]
		}
	}
	if found == nil {
		t.Fatalf("session-a missing: %+v", sessions)
	}
	if found.Title != "清理测试会话" || found.Messages != 2 || found.HumanMessages != 1 {
		t.Fatalf("unexpected session summary: %+v", found)
	}
	if found.FirstPrompt != "清理项目" || strings.Contains(found.FirstPrompt, "system-reminder") {
		t.Fatalf("unexpected first prompt: %q", found.FirstPrompt)
	}
	if found.Source != "workbuddy" || found.SourceLabel != "WorkBuddy" || found.SourcePath != file {
		t.Fatalf("unexpected source metadata: %+v", found)
	}
	if found.Workspace != `D:\AI Work` {
		t.Fatalf("workspace = %q", found.Workspace)
	}
	emptySeen, brokenSeen := false, false
	for _, session := range sessions {
		if session.ID == "workbuddy:empty" && session.Title == "空会话" {
			emptySeen = true
		}
		if session.ID == "workbuddy:broken" && session.ParseError != "" {
			brokenSeen = true
		}
	}
	if !emptySeen || !brokenSeen {
		t.Fatalf("empty/broken sessions not handled: %+v", sessions)
	}
}

func TestGenericSessionAdapterAndDetection(t *testing.T) {
	now := time.Now().UnixMilli()
	root := t.TempDir()
	custom := filepath.Join(root, "my-sessions")
	file := filepath.Join(custom, "nested", "chat.ndjson")
	writeSessionLines(t, file,
		`{"type":"user","content":[{"type":"text","text":"<user_query>生成周报</user_query>"}],"timestamp":`+itoa(now-7200000)+`,"cwd":"D:\\Demo"}`,
		`{"type":"assistant","content":"收到","timestamp":`+itoa(now-3600000)+`}`,
		`{"type":"session-title","title":"周报会话","timestamp":`+itoa(now-2000000)+`}`,
		`{"type":"message","role":"user","content":"继续","timestamp":`+itoa(now-1000000)+`}`,
	)
	if looksLikeDSHSessionsDir(custom) || looksLikeWorkBuddyDir(custom) {
		t.Fatal("generic session directory was mistaken for a built-in format")
	}
	adapter := newCustomSessionAdapter(custom)
	sessions, err := adapter.Scan(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 generic session, got %+v", sessions)
	}
	session := sessions[0]
	if session.Title != "周报会话" || session.Messages != 3 || session.HumanMessages != 2 {
		t.Fatalf("unexpected generic summary: %+v", session)
	}
	if session.FirstPrompt != "生成周报" || session.Workspace != `D:\Demo` {
		t.Fatalf("unexpected generic fields: %+v", session)
	}
	if session.ID != adapter.ID()+":chat" || session.Source != adapter.ID() || session.SourceLabel != adapter.Label() {
		t.Fatalf("unexpected source metadata: %+v", session)
	}
}

func TestNormalizeSessionDirs(t *testing.T) {
	base := t.TempDir()
	a := filepath.Join(base, "a")
	b := filepath.Join(base, "b")
	nested := filepath.Join(a, "nested")
	for _, dir := range []string{a, b, nested} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	roots, errs := normalizeSessionDirs([]string{a, b, nested, a, "relative"})
	if len(roots) != 2 || len(errs) != 1 {
		t.Fatalf("roots=%v errs=%v", roots, errs)
	}
	if !strings.Contains(errs[0], "目录不存在") {
		t.Fatalf("unexpected error: %v", errs)
	}
}

func TestSessionDirsHTTPAndCache(t *testing.T) {
	t.Setenv("DSH_HOME", t.TempDir())
	t.Setenv("WORKBUDDY_HOME", t.TempDir())
	base := t.TempDir()
	projectsRoot := filepath.Join(base, "projects")
	makeCleanupProject(t, projectsRoot, "alpha")
	sessionRoot := filepath.Join(base, "custom-sessions")
	writeSessionLines(t, filepath.Join(sessionRoot, "team", "task.jsonl"),
		`{"type":"session-title","title":"自定义会话","timestamp":1792285200000}`,
		`{"type":"user","content":"给我一个任务","timestamp":1792285210000}`,
		`{"type":"assistant","content":"已完成","timestamp":1792285220000}`,
	)
	dataDir := filepath.Join(base, "data")
	app, err := NewApp(dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	sources := app.State().SessionSources
	if len(sources) < 2 {
		t.Fatalf("expected dsh and workbuddy sources: %+v", sources)
	}
	customID := newCustomSessionAdapter(sessionRoot).ID()

	server := httptest.NewServer(app.Routes(fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("ok")}}))
	defer server.Close()
	body, _ := json.Marshal(map[string]any{
		"roots":       []string{projectsRoot},
		"sessionDirs": []string{sessionRoot},
	})
	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/scan", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tokenHeaderName, app.sessionToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("scan status = %d", resp.StatusCode)
	}
	waitCleanupScan(t, app)

	state := app.State()
	if len(state.Config.SessionDirs) != 1 || pathKey(state.Config.SessionDirs[0]) != pathKey(sessionRoot) {
		t.Fatalf("session dirs not persisted: %+v", state.Config)
	}
	if state.Data == nil || len(state.Data.Sessions) != 1 {
		t.Fatalf("unexpected sessions: %+v", state.Data)
	}
	foundSource := false
	for _, source := range state.SessionSources {
		if source.ID == customID && source.Kind == "auto" && !source.Builtin && source.Exists {
			foundSource = true
		}
	}
	if !foundSource {
		t.Fatalf("custom source metadata missing: %+v", state.SessionSources)
	}
	session := state.Data.Sessions[0]
	if session.Title != "自定义会话" || session.Source != customID || session.SourceLabel == "DSH" {
		t.Fatalf("unexpected session: %+v", session)
	}

	// A fresh App instance should load the cached data with the same session dirs.
	reloaded, err := NewApp(dataDir, true)
	if err != nil {
		t.Fatal(err)
	}
	if cached := reloaded.State(); cached.Data == nil || len(cached.Data.Sessions) != 1 {
		t.Fatalf("cache did not restore custom sessions: %+v", cached)
	}

	req, err = http.NewRequest(http.MethodPost, server.URL+"/api/scan", strings.NewReader(`{"roots":["`+strings.ReplaceAll(projectsRoot, `\`, `\\`)+`"],"sessionDirs":["Z:\\missing-awm-session"]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(tokenHeaderName, app.sessionToken)
	badResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		data, _ := io.ReadAll(badResp.Body)
		t.Fatalf("invalid session dir status = %d body=%s", badResp.StatusCode, string(data))
	}
}
