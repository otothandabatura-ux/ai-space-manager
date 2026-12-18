package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestUserShellDirsAreNotProjectsButProjectsInsideAreFound(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)

	for _, name := range []string{".claude", ".codex", ".workbuddy", ".dsh", ".agents"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	projects := detectProjects(context.Background(), home, nil, nowMs())
	for _, project := range projects {
		if filepath.Clean(project.Path) == filepath.Clean(home) {
			t.Fatalf("user home must not be reported as a project: %+v", project)
		}
	}

	desktopProject := filepath.Join(home, "Desktop", "demo")
	if err := os.MkdirAll(filepath.Join(desktopProject, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	projects = detectProjects(context.Background(), home, nil, nowMs())
	foundDemo := false
	for _, project := range projects {
		if filepath.Clean(project.Path) == filepath.Clean(desktopProject) {
			foundDemo = true
		}
		if filepath.Clean(project.Path) == filepath.Clean(filepath.Dir(desktopProject)) {
			t.Fatalf("Desktop itself must not be reported as a project: %+v", project)
		}
	}
	if !foundDemo {
		t.Fatalf("project inside Desktop was not discovered: %+v", projects)
	}
}
