package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type TrashEntry struct {
	ID           string  `json:"id"`
	ProjectID    string  `json:"projectId"`
	Name         string  `json:"name"`
	OriginalPath string  `json:"originalPath"`
	TrashPath    string  `json:"trashPath"`
	Bytes        int64   `json:"bytes"`
	Files        int64   `json:"files"`
	DeletedAt    int64   `json:"deletedAt"`
	Root         string  `json:"root"`
	Project      Project `json:"project"`
}

type TrashIndex struct {
	Version int          `json:"version"`
	Entries []TrashEntry `json:"entries"`
}

type TrashSummary struct {
	Count int   `json:"count"`
	Bytes int64 `json:"bytes"`
}

type TrashListResult struct {
	Entries []TrashEntry `json:"entries"`
	Count   int          `json:"count"`
	Bytes   int64        `json:"bytes"`
}

type DeleteProjectResult struct {
	Mode        string      `json:"mode"`
	ProjectID   string      `json:"projectId"`
	ProjectName string      `json:"projectName"`
	NewPath     string      `json:"newPath,omitempty"`
	Trash       *TrashEntry `json:"trash,omitempty"`
}

type userOpError struct {
	status  int
	message string
}

func (e *userOpError) Error() string { return e.message }

func opError(status int, format string, args ...any) error {
	return &userOpError{status: status, message: fmt.Sprintf(format, args...)}
}

func pathKey(value string) string {
	return strings.ToLower(filepath.Clean(value))
}

func cloneProject(project Project) Project {
	out := project
	out.AITags = append([]string{}, project.AITags...)
	out.Markers = append([]string{}, project.Markers...)
	out.Reasons = append([]string{}, project.Reasons...)
	out.ProtectedReasons = append([]string{}, project.ProtectedReasons...)
	return out
}

func emptyTrashIndex() TrashIndex {
	return TrashIndex{Version: 1, Entries: []TrashEntry{}}
}

func readTrashIndex(dataDir string) (TrashIndex, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "trash.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return emptyTrashIndex(), nil
		}
		return emptyTrashIndex(), err
	}
	var index TrashIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return emptyTrashIndex(), fmt.Errorf("回收站索引损坏: %w", err)
	}
	if index.Version == 0 {
		index.Version = 1
	}
	if index.Entries == nil {
		index.Entries = []TrashEntry{}
	}
	return index, nil
}

func writeTrashIndex(dataDir string, index TrashIndex) error {
	index.Version = 1
	if index.Entries == nil {
		index.Entries = []TrashEntry{}
	}
	return writeJSONAtomic(filepath.Join(dataDir, "trash.json"), index)
}

func (a *App) TrashList() (TrashListResult, error) {
	a.mu.RLock()
	index, err := readTrashIndex(a.dataDir)
	a.mu.RUnlock()
	if err != nil {
		return TrashListResult{}, opError(http.StatusInternalServerError, "%v", err)
	}
	entries := append([]TrashEntry(nil), index.Entries...)
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].DeletedAt > entries[j].DeletedAt })
	result := TrashListResult{Entries: entries, Count: len(entries)}
	for _, entry := range entries {
		result.Bytes += entry.Bytes
	}
	return result, nil
}

// protectionReasonsLocked must be called with a.mu held (read or write).
func (a *App) protectionReasonsLocked(projectPath string) []string {
	raw := strings.TrimSpace(projectPath)
	if raw == "" {
		return []string{"项目路径为空"}
	}
	if !filepath.IsAbs(raw) {
		return []string{"不是绝对路径"}
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return []string{"项目路径无效"}
	}
	abs = filepath.Clean(abs)
	var reasons []string
	add := func(reason string) {
		for _, existing := range reasons {
			if existing == reason {
				return
			}
		}
		reasons = append(reasons, reason)
	}

	volume := filepath.VolumeName(abs)
	if volume == "" {
		add("不是绝对路径")
	} else {
		volumeRoot := filepath.Clean(volume + string(os.PathSeparator))
		if strings.EqualFold(abs, volumeRoot) {
			add("盘符根目录不可删除")
		}
	}

	home, _ := os.UserHomeDir()
	shellDirs := []struct{ path, label string }{
		{home, "用户主目录"},
		{filepath.Join(home, "Desktop"), "桌面"},
		{filepath.Join(home, "Documents"), "文档"},
		{filepath.Join(home, "Downloads"), "下载"},
		{os.Getenv("OneDrive"), "OneDrive"},
	}
	for _, item := range shellDirs {
		if item.path == "" {
			continue
		}
		// Allow deleting a project inside Desktop/Documents, but never the
		// shell folder itself or any of its ancestors.
		if pathWithin(item.path, abs) {
			add(item.label + "（及其上级目录）不可删除")
			break
		}
	}

	systemDirs := []struct{ path, label string }{
		{os.Getenv("SystemRoot"), "Windows 系统目录"},
		{os.Getenv("ProgramFiles"), "Program Files"},
		{os.Getenv("ProgramFiles(x86)"), "Program Files (x86)"},
		{os.Getenv("ProgramData"), "ProgramData"},
		{os.Getenv("LOCALAPPDATA"), "AppData"},
		{os.Getenv("APPDATA"), "AppData"},
		{filepath.Join(home, ".dsh"), "DSH 状态目录"},
		{filepath.Join(home, ".workbuddy"), "WorkBuddy 状态目录"},
		{filepath.Join(home, ".claude"), "Claude Code 状态目录"},
		{filepath.Join(home, ".cursor"), "Cursor 状态目录"},
		{filepath.Join(home, ".codex"), "Codex 状态目录"},
		{filepath.Join(home, ".gemini"), "Gemini 状态目录"},
		{filepath.Join(home, ".kimi"), "Kimi 状态目录"},
		{filepath.Join(home, ".agents"), "AI 技能/代理状态目录"},
	}
	for _, item := range systemDirs {
		if item.path == "" {
			continue
		}
		if pathWithin(abs, item.path) || pathWithin(item.path, abs) {
			add(item.label + "不可删除")
			break
		}
	}

	if a.dataDir != "" {
		dataDir := filepath.Clean(a.dataDir)
		if pathWithin(abs, dataDir) || pathWithin(dataDir, abs) {
			add("管理器数据目录不可删除")
		}
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if pathWithin(filepath.Clean(exe), abs) {
			add("不能删除包含程序自身的目录")
		}
	}

	roots := append([]string(nil), a.config.Roots...)
	if a.data != nil {
		for _, root := range a.data.Roots {
			roots = append(roots, root.Path)
		}
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		if pathWithin(root, abs) {
			add("不能删除扫描根目录或其上级目录")
			break
		}
	}
	if a.data != nil {
		for _, project := range a.data.Projects {
			other := strings.TrimSpace(project.Path)
			if other == "" || !filepath.IsAbs(other) {
				continue
			}
			otherAbs, err := filepath.Abs(other)
			if err != nil {
				continue
			}
			otherAbs = filepath.Clean(otherAbs)
			if strings.EqualFold(otherAbs, abs) {
				continue
			}
			if pathWithin(otherAbs, abs) {
				add("包含其他项目，请先处理子项目")
				break
			}
		}
	}
	return reasons
}

func sameVolume(a, b string) bool {
	va := strings.ToLower(filepath.VolumeName(filepath.Clean(a)))
	vb := strings.ToLower(filepath.VolumeName(filepath.Clean(b)))
	return va != "" && va == vb
}

func addUniquePath(list []string, value string) []string {
	if value == "" {
		return list
	}
	clean := filepath.Clean(value)
	for _, existing := range list {
		if strings.EqualFold(filepath.Clean(existing), clean) {
			return list
		}
	}
	return append(list, clean)
}

func (a *App) trashBaseCandidates(originalPath string) []string {
	originalPath = filepath.Clean(originalPath)
	var bases []string
	if sameVolume(a.dataDir, originalPath) {
		bases = addUniquePath(bases, filepath.Join(a.dataDir, "trash"))
	}
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" && sameVolume(localAppData, originalPath) {
		bases = addUniquePath(bases, filepath.Join(localAppData, "AISpaceManagerTrash"))
	}
	if volume := filepath.VolumeName(originalPath); volume != "" {
		bases = addUniquePath(bases, filepath.Join(volume+string(os.PathSeparator), ".ai-work-manager-trash"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && sameVolume(home, originalPath) {
		bases = addUniquePath(bases, filepath.Join(home, ".ai-work-manager-trash"))
	}
	return bases
}

func (a *App) chooseTrashBase(originalPath string) (string, error) {
	for _, base := range a.trashBaseCandidates(originalPath) {
		if pathWithin(base, originalPath) {
			continue
		}
		if err := os.MkdirAll(base, 0o700); err != nil {
			continue
		}
		info, err := os.Lstat(base)
		if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || isReparsePoint(base) {
			continue
		}
		return base, nil
	}
	return "", opError(http.StatusInternalServerError, "无法创建回收站目录，请确认数据目录或磁盘可写")
}

func newTrashID(base string) (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		buf := make([]byte, 2)
		if _, err := rand.Read(buf); err != nil {
			return "", err
		}
		id := fmt.Sprintf("t-%s-%s", time.Now().Format("20060102-150405"), hex.EncodeToString(buf))
		if _, err := os.Lstat(filepath.Join(base, id)); os.IsNotExist(err) {
			return id, nil
		}
	}
	return "", fmt.Errorf("无法生成回收站条目编号")
}

func (a *App) trashEntryPathValid(entry TrashEntry) bool {
	if entry.ID == "" || entry.ID == "." || entry.ID == ".." || filepath.Base(entry.ID) != entry.ID {
		return false
	}
	for _, base := range a.trashBaseCandidates(entry.OriginalPath) {
		expected := filepath.Clean(filepath.Join(base, entry.ID))
		if strings.EqualFold(filepath.Clean(entry.TrashPath), expected) {
			return true
		}
	}
	return false
}

func removeTrashEntry(index *TrashIndex, id string) (TrashEntry, bool) {
	for i, entry := range index.Entries {
		if entry.ID == id {
			index.Entries = append(index.Entries[:i], index.Entries[i+1:]...)
			return entry, true
		}
	}
	return TrashEntry{}, false
}

func forceRemoveAll(path string) error {
	if err := os.RemoveAll(path); err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(item string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || isReparsePoint(item) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		_ = os.Chmod(item, 0o777)
		return nil
	})
	return os.RemoveAll(path)
}

func (a *App) removeProjectLocked(path string) {
	if a.data == nil {
		return
	}
	key := pathKey(path)
	filtered := a.data.Projects[:0]
	for _, project := range a.data.Projects {
		if pathKey(project.Path) == key {
			continue
		}
		filtered = append(filtered, project)
	}
	a.data.Projects = filtered
}

func (a *App) finalizeAndSaveLocked(now int64) {
	if a.data == nil {
		return
	}
	finalizeData(a.data, now)
	a.data.GeneratedAt = now
	roots := append([]string(nil), a.config.Roots...)
	if err := writeJSONAtomic(filepath.Join(a.dataDir, "cache.json"), cacheFile{
		Version:     cacheVersion,
		Roots:       roots,
		SessionDirs: append([]string(nil), a.config.SessionDirs...),
		Data:        a.data,
	}); err != nil {
		log.Printf("cache save failed after project operation: %v", err)
	}
}

func (a *App) DeleteProject(projectID, confirmName, mode string, acknowledgePermanent bool) (DeleteProjectResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanning {
		return DeleteProjectResult{}, opError(http.StatusConflict, "扫描正在进行，请稍后再处理项目")
	}
	if a.data == nil {
		return DeleteProjectResult{}, opError(http.StatusBadRequest, "还没有扫描结果，请先扫描目录")
	}
	if mode == "" {
		mode = "trash"
	}
	if mode != "trash" && mode != "permanent" {
		return DeleteProjectResult{}, opError(http.StatusBadRequest, "未知的删除方式")
	}
	var project *Project
	for i := range a.data.Projects {
		if a.data.Projects[i].ID == projectID {
			project = &a.data.Projects[i]
			break
		}
	}
	if project == nil {
		return DeleteProjectResult{}, opError(http.StatusNotFound, "未找到该项目，请先重新扫描")
	}
	if strings.TrimSpace(confirmName) != project.Name {
		return DeleteProjectResult{}, opError(http.StatusBadRequest, "确认名称不匹配，请输入完整项目名")
	}
	if mode == "permanent" && !acknowledgePermanent {
		return DeleteProjectResult{}, opError(http.StatusBadRequest, "永久删除需要确认不可恢复")
	}
	if reasons := a.protectionReasonsLocked(project.Path); len(reasons) > 0 {
		return DeleteProjectResult{}, opError(http.StatusForbidden, "项目受保护，不能删除：%s", strings.Join(reasons, "；"))
	}
	locks, err := readProjectLocks(a.dataDir)
	if err != nil {
		return DeleteProjectResult{}, opError(http.StatusInternalServerError, "读取锁定状态失败: %v", err)
	}
	if _, locked := locks[pathKey(project.Path)]; locked {
		return DeleteProjectResult{}, opError(http.StatusForbidden, "项目已锁定，请先解锁后再删除")
	}
	projectPath := filepath.Clean(project.Path)
	info, err := os.Lstat(projectPath)
	if err != nil {
		if os.IsNotExist(err) {
			return DeleteProjectResult{}, opError(http.StatusNotFound, "项目目录不存在，可能已被移动或删除，请重新扫描")
		}
		return DeleteProjectResult{}, opError(http.StatusInternalServerError, "无法读取项目目录: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(projectPath) {
		return DeleteProjectResult{}, opError(http.StatusForbidden, "项目路径是符号链接或联接点，不能删除")
	}
	if !info.IsDir() {
		return DeleteProjectResult{}, opError(http.StatusBadRequest, "项目路径不是目录，不能删除")
	}
	snapshot := cloneProject(*project)
	now := nowMs()
	if mode == "trash" {
		base, err := a.chooseTrashBase(projectPath)
		if err != nil {
			return DeleteProjectResult{}, err
		}
		id, err := newTrashID(base)
		if err != nil {
			return DeleteProjectResult{}, opError(http.StatusInternalServerError, "移入回收站失败: %v", err)
		}
		dest := filepath.Join(base, id)
		index, err := readTrashIndex(a.dataDir)
		if err != nil {
			return DeleteProjectResult{}, opError(http.StatusInternalServerError, "%v", err)
		}
		if err := os.Rename(projectPath, dest); err != nil {
			return DeleteProjectResult{}, opError(http.StatusInternalServerError, "移入回收站失败: %v", err)
		}
		entry := TrashEntry{
			ID:           id,
			ProjectID:    snapshot.ID,
			Name:         snapshot.Name,
			OriginalPath: projectPath,
			TrashPath:    dest,
			Bytes:        snapshot.Bytes,
			Files:        snapshot.Files,
			DeletedAt:    now,
			Root:         snapshot.Root,
			Project:      snapshot,
		}
		index.Entries = append([]TrashEntry{entry}, index.Entries...)
		if err := writeTrashIndex(a.dataDir, index); err != nil {
			if rbErr := os.Rename(dest, projectPath); rbErr != nil {
				log.Printf("trash rollback failed (%s -> %s): %v", dest, projectPath, rbErr)
				return DeleteProjectResult{}, opError(http.StatusInternalServerError, "保存回收站索引失败且自动回滚失败，目录当前位于：%s", dest)
			}
			return DeleteProjectResult{}, opError(http.StatusInternalServerError, "保存回收站索引失败: %v", err)
		}
		a.removeProjectLocked(projectPath)
		a.finalizeAndSaveLocked(now)
		return DeleteProjectResult{
			Mode:        "trash",
			ProjectID:   snapshot.ID,
			ProjectName: snapshot.Name,
			NewPath:     dest,
			Trash:       &entry,
		}, nil
	}

	if err := forceRemoveAll(projectPath); err != nil {
		return DeleteProjectResult{}, opError(http.StatusInternalServerError, "永久删除失败: %v", err)
	}
	a.removeProjectLocked(projectPath)
	a.finalizeAndSaveLocked(now)
	return DeleteProjectResult{
		Mode:        "permanent",
		ProjectID:   snapshot.ID,
		ProjectName: snapshot.Name,
	}, nil
}

func (a *App) RestoreTrash(id string) (TrashEntry, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanning {
		return TrashEntry{}, opError(http.StatusConflict, "扫描正在进行，请稍后再处理回收站")
	}
	index, err := readTrashIndex(a.dataDir)
	if err != nil {
		return TrashEntry{}, opError(http.StatusInternalServerError, "%v", err)
	}
	var entry *TrashEntry
	for i := range index.Entries {
		if index.Entries[i].ID == id {
			entry = &index.Entries[i]
			break
		}
	}
	if entry == nil {
		return TrashEntry{}, opError(http.StatusNotFound, "回收站中没有这个项目")
	}
	if !a.trashEntryPathValid(*entry) {
		return TrashEntry{}, opError(http.StatusForbidden, "回收站记录路径异常，不能还原")
	}
	if reasons := a.protectionReasonsLocked(entry.OriginalPath); len(reasons) > 0 {
		return TrashEntry{}, opError(http.StatusForbidden, "原位置受保护，不能还原：%s", strings.Join(reasons, "；"))
	}
	trashPath := filepath.Clean(entry.TrashPath)
	info, err := os.Lstat(trashPath)
	if err != nil {
		if os.IsNotExist(err) {
			return TrashEntry{}, opError(http.StatusNotFound, "回收站中的目录不存在")
		}
		return TrashEntry{}, opError(http.StatusInternalServerError, "无法读取回收站目录: %v", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(trashPath) || !info.IsDir() {
		return TrashEntry{}, opError(http.StatusForbidden, "回收站条目路径异常，不能还原")
	}
	originalPath := filepath.Clean(entry.OriginalPath)
	if _, err := os.Lstat(originalPath); err == nil {
		return TrashEntry{}, opError(http.StatusConflict, "原位置已存在同名路径，不能覆盖还原")
	} else if !os.IsNotExist(err) {
		return TrashEntry{}, opError(http.StatusInternalServerError, "无法检查还原位置: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(originalPath), 0o755); err != nil {
		return TrashEntry{}, opError(http.StatusInternalServerError, "无法创建还原目录: %v", err)
	}
	if err := os.Rename(trashPath, originalPath); err != nil {
		return TrashEntry{}, opError(http.StatusInternalServerError, "还原失败: %v", err)
	}
	removed, ok := removeTrashEntry(&index, id)
	if !ok {
		_ = os.Rename(originalPath, trashPath)
		return TrashEntry{}, opError(http.StatusInternalServerError, "回收站记录不存在")
	}
	if err := writeTrashIndex(a.dataDir, index); err != nil {
		_ = os.Rename(originalPath, trashPath)
		return TrashEntry{}, opError(http.StatusInternalServerError, "保存回收站索引失败: %v", err)
	}
	if a.data != nil {
		restored := cloneProject(removed.Project)
		if restored.ID == "" {
			restored.ID = projectID(originalPath)
		}
		restored.Path = originalPath
		a.data.Projects = append(a.data.Projects, restored)
		a.finalizeAndSaveLocked(nowMs())
	}
	return removed, nil
}

func (a *App) DeleteTrashPermanent(id, confirmName string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanning {
		return opError(http.StatusConflict, "扫描正在进行，请稍后再处理回收站")
	}
	index, err := readTrashIndex(a.dataDir)
	if err != nil {
		return opError(http.StatusInternalServerError, "%v", err)
	}
	var entry *TrashEntry
	for i := range index.Entries {
		if index.Entries[i].ID == id {
			entry = &index.Entries[i]
			break
		}
	}
	if entry == nil {
		return opError(http.StatusNotFound, "回收站中没有这个项目")
	}
	if strings.TrimSpace(confirmName) != entry.Name {
		return opError(http.StatusBadRequest, "确认名称不匹配，请输入完整项目名")
	}
	if !a.trashEntryPathValid(*entry) {
		return opError(http.StatusForbidden, "回收站记录路径异常，不能删除")
	}
	if info, err := os.Lstat(entry.TrashPath); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(entry.TrashPath) {
			return opError(http.StatusForbidden, "回收站条目路径是符号链接或联接点，不能删除")
		}
		if err := forceRemoveAll(entry.TrashPath); err != nil {
			return opError(http.StatusInternalServerError, "删除回收站条目失败: %v", err)
		}
	} else if !os.IsNotExist(err) {
		return opError(http.StatusInternalServerError, "无法读取回收站条目: %v", err)
	}
	removeTrashEntry(&index, id)
	if err := writeTrashIndex(a.dataDir, index); err != nil {
		return opError(http.StatusInternalServerError, "保存回收站索引失败: %v", err)
	}
	return nil
}

func (a *App) EmptyTrash(confirm string, acknowledgePermanent bool) (int, int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanning {
		return 0, 0, opError(http.StatusConflict, "扫描正在进行，请稍后再处理回收站")
	}
	if strings.TrimSpace(confirm) != "清空回收站" {
		return 0, 0, opError(http.StatusBadRequest, "请输入“清空回收站”以确认")
	}
	if !acknowledgePermanent {
		return 0, 0, opError(http.StatusBadRequest, "清空回收站需要确认不可恢复")
	}
	index, err := readTrashIndex(a.dataDir)
	if err != nil {
		return 0, 0, opError(http.StatusInternalServerError, "%v", err)
	}
	var remaining []TrashEntry
	removed := 0
	var freed int64
	var failures []string
	for _, entry := range index.Entries {
		if !a.trashEntryPathValid(entry) {
			failures = append(failures, entry.Name+"：回收站记录路径异常")
			remaining = append(remaining, entry)
			continue
		}
		if info, err := os.Lstat(entry.TrashPath); err == nil {
			if info.Mode()&os.ModeSymlink != 0 || isReparsePoint(entry.TrashPath) {
				failures = append(failures, entry.Name+"：路径是符号链接或联接点")
				remaining = append(remaining, entry)
				continue
			}
			if err := forceRemoveAll(entry.TrashPath); err != nil {
				failures = append(failures, entry.Name+"："+err.Error())
				remaining = append(remaining, entry)
				continue
			}
		} else if !os.IsNotExist(err) {
			failures = append(failures, entry.Name+"："+err.Error())
			remaining = append(remaining, entry)
			continue
		}
		removed++
		freed += entry.Bytes
	}
	if remaining == nil {
		remaining = []TrashEntry{}
	}
	if err := writeTrashIndex(a.dataDir, TrashIndex{Version: 1, Entries: remaining}); err != nil {
		return removed, freed, opError(http.StatusInternalServerError, "保存回收站索引失败: %v", err)
	}
	if len(failures) > 0 {
		return removed, freed, opError(http.StatusInternalServerError, "部分回收站条目删除失败：%s", strings.Join(failures, "；"))
	}
	return removed, freed, nil
}
