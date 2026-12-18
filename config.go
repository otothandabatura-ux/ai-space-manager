package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type Config struct {
	Version     int      `json:"version"`
	Roots       []string `json:"roots"`
	SessionDirs []string `json:"sessionDirs"`
	Initialized bool     `json:"initialized"`
	UpdatedAt   int64    `json:"updatedAt"`
}

type Suggestion struct {
	Path        string `json:"path"`
	Label       string `json:"label"`
	Exists      bool   `json:"exists"`
	Recommended bool   `json:"recommended"`
}

const configVersion = 3

func nowMs() int64 { return time.Now().UnixMilli() }

func loadConfig(dataDir string) Config {
	path := filepath.Join(dataDir, "config.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{Version: 1}
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		// A broken config must not stop the portable tool from starting.
		return Config{Version: 1}
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.Roots == nil {
		cfg.Roots = []string{}
	}
	if cfg.SessionDirs == nil {
		cfg.SessionDirs = []string{}
	}
	return cfg
}

func saveConfig(dataDir string, cfg Config) error {
	cfg.Version = configVersion
	cfg.UpdatedAt = nowMs()
	return writeJSONAtomic(filepath.Join(dataDir, "config.json"), cfg)
}

func writeJSONAtomic(path string, value any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	// os.Rename replaces the destination atomically on Windows (MoveFileEx with
	// MOVEFILE_REPLACE_EXISTING). Do not delete the old file first: if the
	// process or antivirus interrupts the copy, the previous file stays intact.
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func normalizeRoots(raw []string) ([]string, []string) {
	home, _ := os.UserHomeDir()
	var accepted []string
	var errs []string
	seen := map[string]bool{}
	for _, item := range raw {
		value := strings.TrimSpace(item)
		value = strings.Trim(value, "\"'")
		if value == "" {
			continue
		}
		if value == "~" {
			value = home
		} else if strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
			value = filepath.Join(home, value[2:])
		}
		abs, err := filepath.Abs(value)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s：路径无效", item))
			continue
		}
		abs = filepath.Clean(abs)
		key := strings.ToLower(abs)
		info, err := os.Stat(abs)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s：目录不存在或无法访问", item))
			continue
		}
		if !info.IsDir() {
			errs = append(errs, fmt.Sprintf("%s：不是目录", item))
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		accepted = append(accepted, abs)
	}
	// Keep only top-most roots; child roots would be scanned twice.
	var kept []string
	for i, candidate := range accepted {
		nested := false
		for j, other := range accepted {
			if i == j {
				continue
			}
			if pathWithin(candidate, other) && strings.ToLower(candidate) != strings.ToLower(other) {
				nested = true
				break
			}
		}
		if !nested {
			kept = append(kept, candidate)
		}
	}
	return kept, errs
}

// normalizeSessionDirs validates custom session source directories using the
// same path rules as scan roots (absolute, existing directories, no nesting).
func normalizeSessionDirs(raw []string) ([]string, []string) {
	return normalizeRoots(raw)
}

func suggestScanDirs() []Suggestion {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return []Suggestion{}
	}
	type candidate struct {
		path        string
		label       string
		recommended bool
	}
	var candidates []candidate
	desktop := filepath.Join(home, "Desktop")
	documents := filepath.Join(home, "Documents")
	downloads := filepath.Join(home, "Downloads")
	candidates = append(candidates,
		candidate{desktop, "桌面", true},
		candidate{documents, "文档", true},
		candidate{downloads, "下载", true},
	)
	if oneDrive := os.Getenv("OneDrive"); oneDrive != "" {
		candidates = append(candidates,
			candidate{filepath.Join(oneDrive, "Desktop"), "OneDrive 桌面", true},
			candidate{filepath.Join(oneDrive, "Documents"), "OneDrive 文档", true},
		)
	}
	for _, name := range []string{
		"projects", "Projects", "dev", "code", "workspace", "workspaces",
		"repos", "source", "src", "Work", "work",
	} {
		p := filepath.Join(home, name)
		if info, err := os.Stat(p); err == nil && info.IsDir() {
			candidates = append(candidates, candidate{p, "开发目录 · " + name, true})
		}
	}
	candidates = append(candidates, candidate{home, "用户主目录（递归）", false})
	for _, root := range defaultScanRoots() {
		candidates = append(candidates, candidate{root, "本地磁盘 " + root, false})
	}

	seen := map[string]bool{}
	out := make([]Suggestion, 0, len(candidates))
	hasRecommended := false
	for _, c := range candidates {
		info, err := os.Stat(c.path)
		if err != nil || !info.IsDir() {
			continue
		}
		abs, err := filepath.Abs(c.path)
		if err != nil {
			continue
		}
		key := strings.ToLower(filepath.Clean(abs))
		if seen[key] {
			continue
		}
		seen[key] = true
		if c.recommended {
			hasRecommended = true
		}
		out = append(out, Suggestion{Path: abs, Label: c.label, Exists: true, Recommended: c.recommended})
	}
	if !hasRecommended {
		for i := range out {
			if strings.EqualFold(out[i].Path, home) {
				out[i].Recommended = true
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Recommended != out[j].Recommended {
			return out[i].Recommended
		}
		return out[i].Label < out[j].Label
	})
	return out
}

// pathWithin reports whether child is the same as or below parent.
func pathWithin(child, parent string) bool {
	c := strings.ToLower(filepath.Clean(child))
	p := strings.ToLower(filepath.Clean(parent))
	if c == p {
		return true
	}
	rel, err := filepath.Rel(p, c)
	if err != nil {
		return false
	}
	return rel != "." && rel != "" && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
}
