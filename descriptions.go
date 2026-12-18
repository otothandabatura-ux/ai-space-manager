package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// descriptions.json is an optional local metadata file in the data directory.
// Keys are project paths and values override the automatically extracted
// description. It keeps the "what is this project?" knowledge separate from
// project files, so the scanner remains read-only towards scanned folders.
type projectDescriptionsFile struct {
	Version      int               `json:"version"`
	Descriptions map[string]string `json:"descriptions"`
}

func readProjectDescriptions(dataDir string) map[string]string {
	raw, err := os.ReadFile(filepath.Join(dataDir, "descriptions.json"))
	if err != nil {
		return nil
	}
	var payload projectDescriptionsFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		log.Printf("descriptions.json parse failed: %v", err)
		return nil
	}
	result := map[string]string{}
	for path, description := range payload.Descriptions {
		key := pathKey(path)
		text := strings.TrimSpace(description)
		if key != "" && text != "" {
			result[key] = text
		}
	}
	return result
}

func makeProject(path, root string, info dirInfo, now int64) Project {
	lastChange := info.lastChange
	if lastChange == 0 {
		lastChange = now
	}
	tags := sortedTags(info.tags)
	label := ""
	for _, id := range aiTagOrder {
		if containsString(tags, id) {
			label = aiTagLabels[id]
			break
		}
	}
	return Project{
		ID:           projectID(path),
		Name:         filepath.Base(path),
		Description:  autoProjectDescription(path, info),
		Path:         path,
		Root:         root,
		AITags:       tags,
		AILabel:      label,
		IsAI:         len(tags) > 0,
		Markers:      info.markers,
		Reasons:      info.reasons,
		LastChange:   lastChange,
		InactiveDays: daysSince(lastChange, now),
		Stale:        daysSince(lastChange, now) >= defaultStaleDays,
		IsGit:        info.isGit,
	}
}

func autoProjectDescription(path string, info dirInfo) string {
	for _, name := range []string{"README.md", "README.zh-CN.md", "README_CN.md", "AGENTS.md", "README.txt"} {
		raw, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			continue
		}
		if len(raw) > 16*1024 {
			cut := 16 * 1024
			for cut > 0 && !utf8.Valid(raw[:cut]) {
				cut--
			}
			raw = raw[:cut]
		}
		text := strings.TrimPrefix(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\ufeff")
		var parts []string
		for _, line := range strings.Split(text, "\n") {
			s := strings.TrimSpace(line)
			if s == "" {
				if len(parts) > 0 {
					break
				}
				continue
			}
			if strings.HasPrefix(s, "```") || strings.HasPrefix(s, "|") || strings.HasPrefix(s, "---") || strings.HasPrefix(s, "<!--") {
				if len(parts) > 0 {
					break
				}
				continue
			}
			s = strings.TrimSpace(strings.TrimLeft(s, "#>*+- "))
			if s == "" || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "![") {
				continue
			}
			s = strings.ReplaceAll(s, "`", "")
			s = strings.ReplaceAll(s, "**", "")
			if !containsCJK(s) {
				continue
			}
			parts = append(parts, s)
			if len([]rune(strings.Join(parts, " "))) >= 100 || len(parts) >= 2 {
				break
			}
		}
		desc := strings.TrimSpace(strings.Join(parts, " "))
		if len([]rune(desc)) >= 8 {
			return truncateRunes(desc, 160)
		}
	}
	label := ""
	for _, id := range aiTagOrder {
		if containsString(info.tags, id) {
			label = aiTagLabels[id]
			break
		}
	}
	markers := info.markers
	if len(markers) > 4 {
		markers = markers[:4]
	}
	markerText := strings.Join(markers, "、")
	if label != "" && markerText != "" {
		return truncateRunes(label+" 相关项目，识别依据："+markerText+"。", 160)
	}
	if markerText != "" {
		return truncateRunes("本地项目目录，识别依据："+markerText+"。", 160)
	}
	return "本地项目目录。"
}

func containsCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return strings.TrimSpace(string(runes[:max])) + "…"
}
