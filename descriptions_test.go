package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectDescriptionExtractionAndOverride(t *testing.T) {
	root := t.TempDir()
	alpha := filepath.Join(root, "alpha")
	if err := os.MkdirAll(filepath.Join(alpha, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(alpha, "README.md"), []byte("# alpha\n\n这是一个用来记录每周阅读计划的中文项目。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	projects := detectProjects(context.Background(), root, map[string]string{}, nowMs())
	var found *Project
	for i := range projects {
		if filepath.Base(projects[i].Path) == "alpha" {
			found = &projects[i]
			break
		}
	}
	if found == nil {
		t.Fatal("alpha project not detected")
	}
	if !strings.Contains(found.Description, "阅读计划") {
		t.Fatalf("unexpected auto description: %q", found.Description)
	}

	dataDir := t.TempDir()
	payload := projectDescriptionsFile{
		Version:      1,
		Descriptions: map[string]string{alpha: "手工维护的中文项目简介。"},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "descriptions.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded := readProjectDescriptions(dataDir)
	if loaded[pathKey(alpha)] != "手工维护的中文项目简介。" {
		t.Fatalf("override not loaded: %#v", loaded)
	}
}

func TestWorkspaceLedgerDescriptionColumn(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "child")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	ledger := "| 项目 | 位置 | 状态 | 常用 AI | 简介 |\n|---|---|---|---|---|\n| 子项目 | `child\\` | 活跃 | DSH | 用于测试的简介列 |\n"
	if err := os.WriteFile(filepath.Join(root, "PROJECTS.md"), []byte(ledger), 0o644); err != nil {
		t.Fatal(err)
	}
	entries := parseWorkspaceLedger(root)
	if len(entries) != 1 {
		t.Fatalf("expected 1 ledger entry, got %d", len(entries))
	}
	if entries[0].description != "用于测试的简介列" {
		t.Fatalf("unexpected description column: %q", entries[0].description)
	}
}
