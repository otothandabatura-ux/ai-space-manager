package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestProjectDeleteKeepsSessionCache(t *testing.T) {
	base := cleanupTestBase(t)
	app, root, dataDir := newCleanupApp(t, base)
	project := makeCleanupProject(t, root, "cache-victim")
	sessionsDir := filepath.Join(base, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessionFile := filepath.Join(sessionsDir, "cache-check.jsonl")
	content := `{"type":"message","role":"user","content":"检查缓存保留","timestamp":1766000000000}` + "\n"
	if err := os.WriteFile(sessionFile, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.StartScanWithSessionDirs([]string{root}, []string{sessionsDir}); err != nil {
		t.Fatal(err)
	}
	waitCleanupScan(t, app)

	state := app.State()
	if state.Data == nil {
		t.Fatal("missing scan data")
	}
	var projectID string
	for _, item := range state.Data.Projects {
		if item.Name == "cache-victim" {
			projectID = item.ID
			break
		}
	}
	if projectID == "" {
		t.Fatalf("project not found: %+v", state.Data.Projects)
	}
	if _, err := app.DeleteProject(projectID, "cache-victim", "trash", false); err != nil {
		t.Fatalf("delete failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dataDir, "cache.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cache cacheFile
	if err := json.Unmarshal(raw, &cache); err != nil {
		t.Fatal(err)
	}
	if cache.Version != cacheVersion {
		t.Fatalf("cache version = %d, want %d", cache.Version, cacheVersion)
	}
	if len(cache.SessionDirs) != 1 || !rootsEqual(cache.SessionDirs, []string{sessionsDir}) {
		t.Fatalf("cache session dirs = %#v, want %#v", cache.SessionDirs, []string{sessionsDir})
	}

	reloaded, err := NewApp(dataDir, false)
	if err != nil {
		t.Fatal(err)
	}
	loaded := reloaded.State()
	if loaded.Data == nil {
		t.Fatal("cache was not restored after restart")
	}
	if len(loaded.Data.Projects) != 0 {
		t.Fatalf("deleted project still present after restart: %+v", loaded.Data.Projects)
	}
	_ = project
}

func TestParseSessionWithUTF8BOM(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bom-session.jsonl")
	body := "\xef\xbb\xbf" + `{"type":"message","role":"user","content":"带 BOM 的会话","timestamp":1766000000000}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	session := parseJSONLSessionFile(context.Background(), path, "bom-session", info, nowMs(), "custom:")
	if session.HumanMessages != 1 || session.Messages != 1 {
		t.Fatalf("unexpected counts: %+v", session)
	}
	if session.ParseError != "" {
		t.Fatalf("unexpected parse error: %s", session.ParseError)
	}
	if session.FirstPrompt != "带 BOM 的会话" {
		t.Fatalf("unexpected prompt: %q", session.FirstPrompt)
	}
}
