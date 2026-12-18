package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

func TestProjectLockBlocksDeleteHTTP(t *testing.T) {
	base := cleanupTestBase(t)
	app, root, _ := newCleanupApp(t, base)
	projectPath := makeCleanupProject(t, root, "lock-me")
	if err := app.StartScan([]string{root}); err != nil {
		t.Fatal(err)
	}
	waitCleanupScan(t, app)
	state := app.State()
	if state.Data == nil || len(state.Data.Projects) != 1 {
		t.Fatalf("unexpected projects: %+v", state.Data)
	}
	project := state.Data.Projects[0]
	if project.Locked || project.ManualLocked || !project.Deletable {
		t.Fatalf("fresh project should be unlocked/deletable, got locked=%v manual=%v deletable=%v", project.Locked, project.ManualLocked, project.Deletable)
	}

	server := httptest.NewServer(app.Routes(fstest.MapFS{
		"index.html": &fstest.MapFile{Data: []byte("<html>ok</html>")},
	}))
	defer server.Close()
	request := func(method, url, body string) (int, map[string]any) {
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

	status, value := request(http.MethodPost, server.URL+"/api/projects/lock", `{"projectId":"`+project.ID+`","locked":true}`)
	if status != http.StatusOK || value["ok"] != true {
		t.Fatalf("lock status=%d value=%v", status, value)
	}
	locks, err := readProjectLocks(app.dataDir)
	if err != nil || locks[pathKey(projectPath)] == "" {
		t.Fatalf("lock file missing entry: %v %#v", err, locks)
	}
	state = app.State()
	locked := state.Data.Projects[0]
	if !locked.Locked || !locked.ManualLocked || locked.Deletable {
		t.Fatalf("locked project state wrong: locked=%v manual=%v deletable=%v", locked.Locked, locked.ManualLocked, locked.Deletable)
	}
	status, value = request(http.MethodPost, server.URL+"/api/projects/delete", `{"projectId":"`+locked.ID+`","confirmName":"`+locked.Name+`","mode":"trash"}`)
	if status != http.StatusForbidden {
		t.Fatalf("delete while locked status=%d value=%v", status, value)
	}
	if _, err := os.Stat(projectPath); err != nil {
		t.Fatalf("locked project directory was changed: %v", err)
	}

	status, value = request(http.MethodPost, server.URL+"/api/projects/lock", `{"projectId":"`+project.ID+`","locked":false}`)
	if status != http.StatusOK || value["ok"] != true {
		t.Fatalf("unlock status=%d value=%v", status, value)
	}
	state = app.State()
	unlocked := state.Data.Projects[0]
	if unlocked.Locked || unlocked.ManualLocked || !unlocked.Deletable {
		t.Fatalf("unlocked project state wrong: locked=%v manual=%v deletable=%v", unlocked.Locked, unlocked.ManualLocked, unlocked.Deletable)
	}
	status, value = request(http.MethodPost, server.URL+"/api/projects/delete", `{"projectId":"`+unlocked.ID+`","confirmName":"`+unlocked.Name+`","mode":"trash"}`)
	if status != http.StatusOK || value["ok"] != true {
		t.Fatalf("delete after unlock status=%d value=%v", status, value)
	}
	if _, err := os.Lstat(projectPath); !os.IsNotExist(err) {
		t.Fatalf("project should be removed after unlock+delete: %v", err)
	}
}

func TestProtectedProjectCannotChangeLock(t *testing.T) {
	base := cleanupTestBase(t)
	app, root, _ := newCleanupApp(t, base)
	app.mu.Lock()
	app.data.Projects = append(app.data.Projects, Project{ID: "protected-test", Name: "protected-test", Path: root})
	app.mu.Unlock()
	if err := app.SetProjectLock("protected-test", true); err == nil || !strings.Contains(err.Error(), "受保护项目始终锁定") {
		t.Fatalf("expected protected lock error, got %v", err)
	}
}
