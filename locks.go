package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type projectLocksFile struct {
	Version int      `json:"version"`
	Locked  []string `json:"locked"`
}

func readProjectLocks(dataDir string) (map[string]string, error) {
	locks := map[string]string{}
	raw, err := os.ReadFile(filepath.Join(dataDir, "locks.json"))
	if err != nil {
		if os.IsNotExist(err) {
			return locks, nil
		}
		return locks, err
	}
	var payload projectLocksFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		return locks, err
	}
	for _, path := range payload.Locked {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		locks[pathKey(path)] = filepath.Clean(path)
	}
	return locks, nil
}

func writeProjectLocks(dataDir string, locks map[string]string) error {
	values := make([]string, 0, len(locks))
	for _, path := range locks {
		if strings.TrimSpace(path) != "" {
			values = append(values, filepath.Clean(path))
		}
	}
	sort.Slice(values, func(i, j int) bool {
		return strings.ToLower(values[i]) < strings.ToLower(values[j])
	})
	return writeJSONAtomic(filepath.Join(dataDir, "locks.json"), projectLocksFile{
		Version: 1,
		Locked:  values,
	})
}

func (a *App) SetProjectLock(projectID string, locked bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanning {
		return opError(http.StatusConflict, "扫描正在进行，请稍后再修改锁定状态")
	}
	if a.data == nil {
		return opError(http.StatusBadRequest, "还没有扫描结果，请先扫描目录")
	}
	var project *Project
	for i := range a.data.Projects {
		if a.data.Projects[i].ID == projectID {
			project = &a.data.Projects[i]
			break
		}
	}
	if project == nil {
		return opError(http.StatusNotFound, "未找到该项目，请先重新扫描")
	}
	if reasons := a.protectionReasonsLocked(project.Path); len(reasons) > 0 {
		return opError(http.StatusForbidden, "受保护项目始终锁定，不能修改锁定状态：%s", strings.Join(reasons, "；"))
	}
	locks, err := readProjectLocks(a.dataDir)
	if err != nil {
		return opError(http.StatusInternalServerError, "读取锁定状态失败: %v", err)
	}
	key := pathKey(project.Path)
	if locked {
		locks[key] = filepath.Clean(project.Path)
	} else {
		delete(locks, key)
	}
	if err := writeProjectLocks(a.dataDir, locks); err != nil {
		return opError(http.StatusInternalServerError, "保存锁定状态失败: %v", err)
	}
	log.Printf("project lock updated: %s locked=%v", project.Name, locked)
	return nil
}
