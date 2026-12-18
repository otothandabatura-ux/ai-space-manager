package main

import (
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

func cleanupTestBase(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp(home, ".awm-cleanup-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	return base
}

func makeCleanupProject(t *testing.T, root, name string) string {
	t.Helper()
	project := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("project "+name), 0o644); err != nil {
		t.Fatal(err)
	}
	return project
}

func waitCleanupScan(t *testing.T, app *App) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		state := app.State()
		if state.Scan.State == "done" || state.Scan.State == "error" {
			if state.Scan.State != "done" {
				t.Fatalf("scan failed: %s", state.Scan.Error)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("scan timed out: %+v", state.Scan)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func newCleanupApp(t *testing.T, base string) (*App, string, string) {
	t.Helper()
	root := filepath.Join(base, "scan")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(filepath.Join(base, "data"), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.StartScan([]string{root}); err != nil {
		t.Fatal(err)
	}
	waitCleanupScan(t, app)
	return app, root, filepath.Join(base, "data")
}

func TestProtectionReasons(t *testing.T) {
	base := cleanupTestBase(t)
	app, _, dataDir := newCleanupApp(t, base)
	project := makeCleanupProject(t, filepath.Join(base, "scan"), "safe-project")
	app.config.Roots = []string{filepath.Join(base, "scan")}

	if reasons := app.protectionReasonsLocked(project); len(reasons) != 0 {
		t.Fatalf("safe project should be deletable, got %#v", reasons)
	}
	home, _ := os.UserHomeDir()
	for _, protected := range []string{
		home,
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "Documents"),
		filepath.Join(home, "Downloads"),
		dataDir,
		filepath.Join(base, "scan"),
		base,
	} {
		reasons := app.protectionReasonsLocked(protected)
		if len(reasons) == 0 {
			t.Errorf("path %q should be protected", protected)
		}
	}
	if systemRoot := os.Getenv("SystemRoot"); systemRoot != "" {
		if reasons := app.protectionReasonsLocked(systemRoot); len(reasons) == 0 {
			t.Errorf("system root should be protected")
		}
	}
	if reasons := app.protectionReasonsLocked(`relative\path`); len(reasons) == 0 {
		t.Errorf("relative path should be rejected")
	}
}

func TestTrashRestoreAndPermanentHTTP(t *testing.T) {
	base := cleanupTestBase(t)
	app, root, _ := newCleanupApp(t, base)
	projectPath := makeCleanupProject(t, root, "trash-me")
	if err := app.StartScan([]string{root}); err != nil {
		t.Fatal(err)
	}
	waitCleanupScan(t, app)
	state := app.State()
	if state.Data == nil || len(state.Data.Projects) != 1 {
		t.Fatalf("unexpected projects: %+v", state.Data)
	}
	project := state.Data.Projects[0]
	if !project.Deletable || project.Protected {
		t.Fatalf("expected deletable project, got protected=%v reasons=%v", project.Protected, project.ProtectedReasons)
	}

	server := httptest.NewServer(app.Routes(fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")},
	}))
	defer server.Close()

	getJSON := func(method, url, body string) (int, map[string]any) {
		t.Helper()
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, url, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(tokenHeaderName, app.sessionToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		var value map[string]any
		_ = json.Unmarshal(raw, &value)
		return resp.StatusCode, value
	}

	status, _ := getJSON(http.MethodGet, server.URL+"/api/state", "")
	if status != http.StatusOK {
		t.Fatalf("state status = %d", status)
	}
	status, value := getJSON(http.MethodPost, server.URL+"/api/projects/delete", `{"projectId":"`+project.ID+`","confirmName":"wrong","mode":"trash"}`)
	if status != http.StatusBadRequest || value["ok"] != false {
		t.Fatalf("wrong confirm status=%d value=%v", status, value)
	}
	status, value = getJSON(http.MethodPost, server.URL+"/api/projects/delete", `{"projectId":"`+project.ID+`","confirmName":"`+project.Name+`","mode":"permanent","acknowledgePermanent":false}`)
	if status != http.StatusBadRequest {
		t.Fatalf("permanent without ack status=%d value=%v", status, value)
	}
	status, value = getJSON(http.MethodPost, server.URL+"/api/projects/delete", `{"projectId":"`+project.ID+`","confirmName":"`+project.Name+`","mode":"trash"}`)
	if status != http.StatusOK || value["ok"] != true || value["mode"] != "trash" {
		t.Fatalf("delete to trash status=%d value=%v", status, value)
	}
	if _, err := os.Lstat(projectPath); !os.IsNotExist(err) {
		t.Fatalf("project should be moved away: %v", err)
	}
	afterDelete := app.State()
	if afterDelete.Data == nil || len(afterDelete.Data.Projects) != 0 || afterDelete.Data.Stats.ProjectCount != 0 || afterDelete.Trash.Count != 1 {
		t.Fatalf("unexpected state after delete: %+v", afterDelete)
	}

	trashReq, err := http.NewRequest(http.MethodGet, server.URL+"/api/trash", nil)
	if err != nil {
		t.Fatal(err)
	}
	trashReq.Header.Set(tokenHeaderName, app.sessionToken)
	trashResp, err := http.DefaultClient.Do(trashReq)
	if err != nil {
		t.Fatal(err)
	}
	trashRaw, err := io.ReadAll(trashResp.Body)
	trashResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var trashList TrashListResult
	if err := json.Unmarshal(trashRaw, &trashList); err != nil {
		t.Fatal(err)
	}
	if trashList.Count != 1 || len(trashList.Entries) != 1 {
		t.Fatalf("trash list = %+v", trashList)
	}
	entry := trashList.Entries[0]
	if _, err := os.Stat(entry.TrashPath); err != nil {
		t.Fatalf("trash path missing: %v", err)
	}

	status, value = getJSON(http.MethodPost, server.URL+"/api/trash/restore", `{"id":"`+entry.ID+`"}`)
	if status != http.StatusOK || value["ok"] != true {
		t.Fatalf("restore status=%d value=%v", status, value)
	}
	if _, err := os.Stat(projectPath); err != nil {
		t.Fatalf("restored project missing: %v", err)
	}
	if restored := app.State(); restored.Data == nil || len(restored.Data.Projects) != 1 || restored.Trash.Count != 0 {
		t.Fatalf("unexpected state after restore: %+v", restored)
	}

	// Delete to trash again, then permanently remove the trash entry.
	if _, err := app.DeleteProject(project.ID, project.Name, "trash", false); err != nil {
		t.Fatal(err)
	}
	entries, err := app.TrashList()
	if err != nil {
		t.Fatal(err)
	}
	entry = entries.Entries[0]
	status, _ = getJSON(http.MethodPost, server.URL+"/api/trash/delete", `{"id":"`+entry.ID+`","confirmName":"wrong"}`)
	if status != http.StatusBadRequest {
		t.Fatalf("wrong trash confirm status=%d", status)
	}
	status, value = getJSON(http.MethodPost, server.URL+"/api/trash/delete", `{"id":"`+entry.ID+`","confirmName":"`+entry.Name+`"}`)
	if status != http.StatusOK || value["ok"] != true {
		t.Fatalf("permanent trash delete status=%d value=%v", status, value)
	}
	if _, err := os.Lstat(entry.TrashPath); !os.IsNotExist(err) {
		t.Fatalf("trash entry still exists: %v", err)
	}
}

func TestProtectedDeleteAndEmptyTrash(t *testing.T) {
	base := cleanupTestBase(t)
	app, root, _ := newCleanupApp(t, base)
	first := makeCleanupProject(t, root, "first")
	_ = first
	second := makeCleanupProject(t, root, "second")
	if err := app.StartScan([]string{root}); err != nil {
		t.Fatal(err)
	}
	waitCleanupScan(t, app)

	// Treat the first project as the configured scan root to exercise the guard.
	state := app.State()
	if state.Data == nil || len(state.Data.Projects) != 2 {
		t.Fatalf("unexpected projects: %+v", state.Data)
	}
	var target Project
	for _, project := range state.Data.Projects {
		if project.Path == first || project.Path == second {
			target = project
			break
		}
	}
	if target.ID == "" {
		t.Fatal("project not found")
	}
	app.config.Roots = []string{target.Path}
	if _, err := app.DeleteProject(target.ID, target.Name, "trash", false); err == nil {
		t.Fatal("protected delete should fail")
	} else if failure, ok := err.(*userOpError); !ok || failure.status != http.StatusForbidden {
		t.Fatalf("protected delete error = %v", err)
	}
	app.config.Roots = []string{root}

	// Delete both remaining projects to trash, then permanently remove one.
	var ids []string
	for _, project := range state.Data.Projects {
		if _, err := app.DeleteProject(project.ID, project.Name, "trash", false); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, project.ID)
	}
	list, err := app.TrashList()
	if err != nil {
		t.Fatal(err)
	}
	if list.Count != 2 {
		t.Fatalf("trash count = %d", list.Count)
	}
	if err := app.DeleteTrashPermanent(list.Entries[0].ID, list.Entries[0].Name); err != nil {
		t.Fatal(err)
	}
	if _, _, err := app.EmptyTrash("wrong", true); err == nil {
		t.Fatal("wrong empty confirmation should fail")
	}
	if _, _, err := app.EmptyTrash("清空回收站", false); err == nil {
		t.Fatal("empty without acknowledgement should fail")
	}
	removed, _, err := app.EmptyTrash("清空回收站", true)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("empty removed = %d, want 1", removed)
	}
	if list, err := app.TrashList(); err != nil || list.Count != 0 {
		t.Fatalf("trash should be empty: list=%+v err=%v", list, err)
	}
}

func TestTrashPathValidation(t *testing.T) {
	base := cleanupTestBase(t)
	app, _, _ := newCleanupApp(t, base)
	if app.trashEntryPathValid(TrashEntry{ID: "../escape", OriginalPath: filepath.Join(base, "scan", "x"), TrashPath: filepath.Join(base, "escape")}) {
		t.Fatal("path traversal id must be rejected")
	}
	if app.trashEntryPathValid(TrashEntry{ID: "t-valid", OriginalPath: filepath.Join(base, "scan", "x"), TrashPath: filepath.Join(base, "data", "trash", "t-valid")}) != true {
		t.Fatal("valid trash path should be accepted")
	}
	if app.trashEntryPathValid(TrashEntry{ID: "t-valid", OriginalPath: filepath.Join(base, "scan", "x"), TrashPath: filepath.Join(base, "data", "trash", "t-other")}) {
		t.Fatal("mismatched trash path must be rejected")
	}
}
