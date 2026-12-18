package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceContainerExpandsLedgerAndMarkers(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "AI Work")
	writeTestFile(t, filepath.Join(workspace, "PROJECTS.md"), `# 项目总账

| 项目 | 位置 | 状态 | 常用 AI | 备注 |
|---|---|---|---|---|
| 写作：测试项目 | `+"`projects\\alpha\\`"+` | 活跃 | DSH | `+"`projects\\alpha\\AGENTS.md`"+` |
| 无标记项目 | `+"`BrowserSkill\\`"+` | 活跃 | WorkBuddy | 记录 |
| 外部路径 | `+"`~/.workbuddy\\skills\\foo`"+` | 活跃 | WorkBuddy | 忽略外部路径 |
`)
	writeTestFile(t, filepath.Join(workspace, "AGENTS.md"), "# workspace")
	writeTestFile(t, filepath.Join(workspace, "projects", "alpha", "AGENTS.md"), "# alpha")
	if err := os.MkdirAll(filepath.Join(workspace, "BrowserSkill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspace, "projects", "beta", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// prompts/skills alone must not turn agent inboxes into projects.
	writeTestFile(t, filepath.Join(workspace, "agents", "chatgpt", "prompts", "note.md"), "note")
	if err := os.MkdirAll(filepath.Join(workspace, "gameauto", "game-player-mcp", ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	projects := detectProjects(context.Background(), root, map[string]string{}, time.Now().UnixMilli())
	byPath := map[string]Project{}
	for _, project := range projects {
		byPath[strings.ToLower(filepath.Clean(project.Path))] = project
	}

	if _, ok := byPath[strings.ToLower(filepath.Clean(workspace))]; ok {
		t.Fatalf("workspace container should not be listed as a project: %#v", projects)
	}
	alpha, ok := byPath[strings.ToLower(filepath.Join(workspace, "projects", "alpha"))]
	if !ok {
		t.Fatalf("ledger project alpha missing: %#v", projects)
	}
	if alpha.Name != "写作：测试项目" {
		t.Fatalf("alpha name = %q", alpha.Name)
	}
	if !containsString(alpha.AITags, "dsh") {
		t.Fatalf("alpha tags = %#v, want dsh from ledger", alpha.AITags)
	}
	if !containsString(alpha.Reasons, "PROJECTS.md 项目登记") {
		t.Fatalf("alpha reasons = %#v", alpha.Reasons)
	}
	if _, ok := byPath[strings.ToLower(filepath.Join(workspace, "BrowserSkill"))]; !ok {
		t.Fatalf("unmarked ledger project BrowserSkill missing: %#v", projects)
	}
	if _, ok := byPath[strings.ToLower(filepath.Join(workspace, "projects", "beta"))]; !ok {
		t.Fatalf("nested generic project beta missing: %#v", projects)
	}
	if _, ok := byPath[strings.ToLower(filepath.Join(workspace, "gameauto", "game-player-mcp"))]; !ok {
		t.Fatalf("nested generic project game-player-mcp missing: %#v", projects)
	}
	if _, ok := byPath[strings.ToLower(filepath.Join(workspace, "agents", "chatgpt"))]; ok {
		t.Fatalf("prompts-only agent inbox must not be a project: %#v", projects)
	}
	for _, project := range projects {
		if strings.Contains(strings.ToLower(project.Path), "workbuddy\\skills") {
			t.Fatalf("external ledger path must not be included: %#v", project.Path)
		}
	}
}

func TestWorkspaceWithoutChildProjectsIsProject(t *testing.T) {
	root := t.TempDir()
	workspace := filepath.Join(root, "Lone")
	writeTestFile(t, filepath.Join(workspace, "PROJECTS.md"), "# 项目总账\n\n没有子项目\n")
	projects := detectProjects(context.Background(), root, nil, time.Now().UnixMilli())
	if len(projects) != 1 || !strings.EqualFold(filepath.Clean(projects[0].Path), filepath.Clean(workspace)) {
		t.Fatalf("expected lone workspace as project, got %#v", projects)
	}
}

func TestContainerWithChildProjectIsProtected(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "AI Work")
	child := filepath.Join(parent, "projects", "writing")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	app := &App{
		dataDir: filepath.Join(root, "manager-data"),
		data: &ScanData{Projects: []Project{
			{Path: parent, Name: "AI Work"},
			{Path: child, Name: "writing"},
		}},
	}
	parentReasons := app.protectionReasonsLocked(parent)
	if !containsString(parentReasons, "包含其他项目，请先处理子项目") {
		t.Fatalf("parent reasons = %#v, want child-project protection", parentReasons)
	}
	childReasons := app.protectionReasonsLocked(child)
	if containsString(childReasons, "包含其他项目，请先处理子项目") {
		t.Fatalf("child should not be protected for containing other projects: %#v", childReasons)
	}
}
