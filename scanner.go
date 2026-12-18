package main

import (
	"context"
	cryptorand "crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultStaleDays = 90
	maxDetectDepth   = 5
	cacheVersion     = 3
)

var aiTagLabels = map[string]string{
	"dsh":        "DSH",
	"workbuddy":  "WorkBuddy",
	"claudecode": "Claude Code",
	"cursor":     "Cursor",
	"codex":      "Codex",
	"gemini":     "Gemini",
	"kimi":       "Kimi",
	"chatgpt":    "ChatGPT",
	"doubao":     "豆包",
	"ai-sdk":     "AI SDK",
	"agent":      "Agent",
	"ai-generic": "AI 痕迹",
}

var aiTagOrder = []string{
	"dsh", "workbuddy", "claudecode", "cursor", "codex",
	"gemini", "kimi", "chatgpt", "doubao", "ai-sdk", "agent", "ai-generic",
}

var excludedDirNames = map[string]bool{
	"node_modules": true, "vendor": true, "bower_components": true,
	"dist": true, "build": true, "out": true, "target": true,
	"bin": true, "obj": true, "coverage": true, "__pycache__": true,
	".venv": true, "venv": true, "env": true, "virtualenv": true,
	".next": true, ".nuxt": true, ".turbo": true, ".cache": true,
	"cache": true, "caches": true, "tmp": true, "temp": true,
	"appdata": true, "application data": true, "windows": true,
	"$recycle.bin": true, "system volume information": true,
	"program files": true, "program files (x86)": true, "programdata": true,
	"perflogs": true, "recovery": true, "msocache": true,
}

type Project struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	Path             string   `json:"path"`
	Root             string   `json:"root"`
	AITags           []string `json:"aiTags"`
	AILabel          string   `json:"aiLabel"`
	IsAI             bool     `json:"isAI"`
	Markers          []string `json:"markers"`
	Reasons          []string `json:"reasons"`
	Bytes            int64    `json:"bytes"`
	Files            int64    `json:"files"`
	LastChange       int64    `json:"lastChange"`
	InactiveDays     int      `json:"inactiveDays"`
	Stale            bool     `json:"stale"`
	IsGit            bool     `json:"isGit"`
	ScanErrors       int      `json:"scanErrors"`
	Protected        bool     `json:"protected"`
	ProtectedReasons []string `json:"protectedReasons"`
	Locked           bool     `json:"locked"`
	ManualLocked     bool     `json:"manualLocked"`
	Deletable        bool     `json:"deletable"`
}

type RootInfo struct {
	Path         string `json:"path"`
	Exists       bool   `json:"exists"`
	ProjectCount int    `json:"projectCount"`
	Bytes        int64  `json:"bytes"`
	Files        int64  `json:"files"`
}

type Session struct {
	ID            string `json:"id"`
	Title         string `json:"title"`
	Cwd           string `json:"cwd"`
	Workspace     string `json:"workspace"`
	Source        string `json:"source"`
	SourceLabel   string `json:"sourceLabel"`
	SourcePath    string `json:"sourcePath"`
	Messages      int    `json:"messages"`
	HumanMessages int    `json:"humanMessages"`
	FirstPrompt   string `json:"firstPrompt"`
	CreatedAt     int64  `json:"createdAt"`
	LastActive    int64  `json:"lastActive"`
	Bytes         int64  `json:"bytes"`
	InactiveDays  int    `json:"inactiveDays"`
	ParseError    string `json:"parseError,omitempty"`
}

type TagInfo struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Projects int    `json:"projects"`
	Bytes    int64  `json:"bytes"`
	Files    int64  `json:"files"`
}

type ToolInfo struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Path     string `json:"path"`
	Note     string `json:"note"`
	Exists   bool   `json:"exists"`
	Projects int    `json:"projects"`
	Bytes    int64  `json:"bytes"`
}

type Stats struct {
	ProjectCount      int   `json:"projectCount"`
	AICount           int   `json:"aiCount"`
	UnclassifiedCount int   `json:"unclassifiedCount"`
	StaleCount        int   `json:"staleCount"`
	TotalBytes        int64 `json:"totalBytes"`
	TotalFiles        int64 `json:"totalFiles"`
	SessionCount      int   `json:"sessionCount"`
	SessionBytes      int64 `json:"sessionBytes"`
	StaleDays         int   `json:"staleDays"`
	GeneratedAt       int64 `json:"generatedAt"`
}

type ScanData struct {
	GeneratedAt int64      `json:"generatedAt"`
	Roots       []RootInfo `json:"roots"`
	Projects    []Project  `json:"projects"`
	Sessions    []Session  `json:"sessions"`
	Tags        []TagInfo  `json:"tags"`
	Tools       []ToolInfo `json:"tools"`
	Stats       Stats      `json:"stats"`
}

type ScanProgress struct {
	State         string `json:"state"`
	Phase         string `json:"phase"`
	Current       string `json:"current"`
	RootsTotal    int    `json:"rootsTotal"`
	RootsDone     int    `json:"rootsDone"`
	ProjectsFound int    `json:"projectsFound"`
	FilesScanned  int64  `json:"filesScanned"`
	BytesScanned  int64  `json:"bytesScanned"`
	StartedAt     int64  `json:"startedAt"`
	FinishedAt    int64  `json:"finishedAt"`
	Error         string `json:"error,omitempty"`
}

type AppInfo struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Mode     string `json:"mode"`
	DataDir  string `json:"dataDir"`
	Portable bool   `json:"portable"`
}

type StateResponse struct {
	App            AppInfo             `json:"app"`
	Config         Config              `json:"config"`
	Suggestions    []Suggestion        `json:"suggestions"`
	SessionSources []SessionSourceInfo `json:"sessionSources"`
	Scan           ScanProgress        `json:"scan"`
	Data           *ScanData           `json:"data"`
	Trash          TrashSummary        `json:"trash"`
}

type cacheFile struct {
	Version     int       `json:"version"`
	Roots       []string  `json:"roots"`
	SessionDirs []string  `json:"sessionDirs"`
	Data        *ScanData `json:"data"`
}

type App struct {
	mu           sync.RWMutex
	dataDir      string
	portable     bool
	sessionToken string
	config       Config
	data         *ScanData
	scan         ScanProgress
	scanning     bool
	cancel       context.CancelFunc
}

func NewApp(dataDir string, portable bool) (*App, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	tokenBytes := make([]byte, 32)
	if _, err := cryptorand.Read(tokenBytes); err != nil {
		return nil, fmt.Errorf("初始化本地访问令牌失败: %w", err)
	}
	app := &App{
		dataDir:      dataDir,
		portable:     portable,
		sessionToken: hex.EncodeToString(tokenBytes),
		config:       loadConfig(dataDir),
		scan:         ScanProgress{State: "idle"},
	}
	// Version 1 config had no automatic disk roots. Migrate once by adding the
	// local fixed disks. Version 3 only adds sessionDirs, so keep user roots.
	if len(app.config.Roots) == 0 || app.config.Version < 2 {
		merged := append(append([]string(nil), app.config.Roots...), defaultScanRoots()...)
		if accepted, _ := normalizeRoots(merged); len(accepted) > 0 {
			app.config.Roots = accepted
		}
	}
	if app.config.SessionDirs == nil {
		app.config.SessionDirs = []string{}
	}
	app.config.Version = configVersion
	if cache := loadCache(dataDir); cache != nil && cache.Data != nil &&
		rootsEqual(cache.Roots, app.config.Roots) &&
		rootsEqual(cache.SessionDirs, app.config.SessionDirs) {
		app.data = cache.Data
	}
	return app, nil
}

func loadCache(dataDir string) *cacheFile {
	raw, err := os.ReadFile(filepath.Join(dataDir, "cache.json"))
	if err != nil {
		return nil
	}
	var cache cacheFile
	if err := json.Unmarshal(raw, &cache); err != nil {
		return nil
	}
	// Detection rules changed in cache v2 (workspace containers are expanded
	// into their child projects). Force a fresh scan rather than showing an old
	// flat parent-folder result.
	if cache.Version < cacheVersion {
		return nil
	}
	return &cache
}

func (a *App) ConfigRoots() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]string(nil), a.config.Roots...)
}

func (a *App) ConfigSessionDirs() []string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return append([]string(nil), a.config.SessionDirs...)
}

func (a *App) State() StateResponse {
	suggestions := suggestScanDirs()
	descriptions := readProjectDescriptions(a.dataDir)
	locks, lockErr := readProjectLocks(a.dataDir)
	if lockErr != nil {
		log.Printf("project locks read failed: %v", lockErr)
		locks = map[string]string{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	cfg := a.config
	cfg.Roots = append([]string(nil), a.config.Roots...)
	cfg.SessionDirs = append([]string(nil), a.config.SessionDirs...)
	var dataCopy *ScanData
	if a.data != nil {
		copyData := *a.data
		copyData.Projects = append([]Project(nil), a.data.Projects...)
		for i := range copyData.Projects {
			if desc, ok := descriptions[pathKey(copyData.Projects[i].Path)]; ok {
				copyData.Projects[i].Description = desc
			}
			reasons := a.protectionReasonsLocked(copyData.Projects[i].Path)
			copyData.Projects[i].Protected = len(reasons) > 0
			copyData.Projects[i].ProtectedReasons = reasons
			_, manualLocked := locks[pathKey(copyData.Projects[i].Path)]
			copyData.Projects[i].ManualLocked = manualLocked
			copyData.Projects[i].Locked = len(reasons) > 0 || manualLocked
			copyData.Projects[i].Deletable = !copyData.Projects[i].Locked && !a.scanning
		}
		dataCopy = &copyData
	}
	trashIndex, err := readTrashIndex(a.dataDir)
	if err != nil {
		log.Printf("trash index read failed: %v", err)
		trashIndex = TrashIndex{Version: 1, Entries: []TrashEntry{}}
	}
	trashSummary := TrashSummary{Count: len(trashIndex.Entries)}
	for _, entry := range trashIndex.Entries {
		trashSummary.Bytes += entry.Bytes
	}
	return StateResponse{
		App: AppInfo{
			Name:     appName,
			Version:  appVersion,
			Mode:     "local-manager",
			DataDir:  a.dataDir,
			Portable: a.portable,
		},
		Config:         cfg,
		Suggestions:    suggestions,
		SessionSources: sessionSourceInfos(defaultSessionAdapters(cfg.SessionDirs)),
		Scan:           a.scan,
		Data:           dataCopy,
		Trash:          trashSummary,
	}
}

func (a *App) SetScanError(err error) {
	if err == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.scanning {
		return
	}
	a.scan.State = "error"
	a.scan.Error = err.Error()
	a.scan.FinishedAt = nowMs()
}

func (a *App) StartScan(roots []string) error {
	return a.startScan(roots, nil, false)
}

// StartScanWithSessionDirs updates the custom session directories together
// with scan roots. Passing an empty slice clears the custom directories.
func (a *App) StartScanWithSessionDirs(roots []string, sessionDirs []string) error {
	return a.startScan(roots, sessionDirs, true)
}

func (a *App) startScan(roots []string, sessionDirs []string, updateSessionDirs bool) error {
	a.mu.Lock()
	if a.scanning {
		a.mu.Unlock()
		return fmt.Errorf("已有扫描正在进行")
	}
	input := roots
	if len(input) == 0 {
		input = append([]string(nil), a.config.Roots...)
	}
	if len(input) == 0 {
		a.mu.Unlock()
		return fmt.Errorf("请至少选择一个扫描目录")
	}
	accepted, errs := normalizeRoots(input)
	if len(errs) > 0 {
		a.mu.Unlock()
		return fmt.Errorf("%s", strings.Join(errs, "；"))
	}
	if len(accepted) == 0 {
		a.mu.Unlock()
		return fmt.Errorf("没有有效的扫描目录")
	}
	nextSessionDirs := append([]string(nil), a.config.SessionDirs...)
	if updateSessionDirs {
		normalized, errs := normalizeSessionDirs(sessionDirs)
		if len(errs) > 0 {
			a.mu.Unlock()
			return fmt.Errorf("会话目录无效：%s", strings.Join(errs, "；"))
		}
		nextSessionDirs = normalized
	}
	cfg := a.config
	cfg.Roots = append([]string(nil), accepted...)
	cfg.SessionDirs = append([]string(nil), nextSessionDirs...)
	cfg.Initialized = true
	if err := saveConfig(a.dataDir, cfg); err != nil {
		a.mu.Unlock()
		return fmt.Errorf("保存配置失败: %w", err)
	}
	prevSessionDirs := a.config.SessionDirs
	cfg.Version = configVersion
	cfg.UpdatedAt = nowMs()
	a.config = cfg
	if a.data != nil {
		oldRoots := make([]string, 0, len(a.data.Roots))
		for _, r := range a.data.Roots {
			oldRoots = append(oldRoots, r.Path)
		}
		if !rootsEqual(oldRoots, accepted) || !rootsEqual(prevSessionDirs, nextSessionDirs) {
			a.data = nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.scanning = true
	now := nowMs()
	a.scan = ScanProgress{
		State:      "scanning",
		Phase:      "detect",
		RootsTotal: len(accepted),
		StartedAt:  now,
	}
	a.mu.Unlock()

	go a.runScan(ctx, cancel, accepted, nextSessionDirs, now)
	return nil
}

func (a *App) CancelScan() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.scanning || a.cancel == nil {
		return fmt.Errorf("当前没有正在进行的扫描")
	}
	a.cancel()
	return nil
}

func (a *App) updateScan(fn func(*ScanProgress)) {
	a.mu.Lock()
	fn(&a.scan)
	a.mu.Unlock()
}

func (a *App) finishScanCancelled() {
	a.mu.Lock()
	a.scanning = false
	a.cancel = nil
	a.scan.State = "cancelled"
	a.scan.FinishedAt = nowMs()
	a.scan.Current = ""
	a.mu.Unlock()
}

func (a *App) finishScanError(err error) {
	a.mu.Lock()
	a.scanning = false
	a.cancel = nil
	a.scan.State = "error"
	a.scan.Error = err.Error()
	a.scan.FinishedAt = nowMs()
	a.scan.Current = ""
	a.mu.Unlock()
}

func (a *App) runScan(ctx context.Context, cancel context.CancelFunc, roots []string, sessionDirs []string, started int64) {
	defer cancel()
	defer func() {
		if recovered := recover(); recovered != nil {
			a.finishScanError(fmt.Errorf("扫描内部错误: %v", recovered))
		}
	}()

	workspaces := loadDSHWorkspaces()
	allProjects := make([]Project, 0)
	seenPaths := map[string]bool{}
	rootCandidateProjects := make(map[string]int)

	for i, root := range roots {
		if ctx.Err() != nil {
			a.finishScanCancelled()
			return
		}
		a.updateScan(func(p *ScanProgress) {
			p.Phase = "detect"
			p.Current = root
			p.RootsDone = i
		})
		projects := detectProjects(ctx, root, workspaces, nowMs())
		if ctx.Err() != nil {
			a.finishScanCancelled()
			return
		}
		for _, project := range projects {
			key := strings.ToLower(project.Path)
			if seenPaths[key] {
				continue
			}
			seenPaths[key] = true
			rootCandidateProjects[root]++
			allProjects = append(allProjects, project)
		}
		a.updateScan(func(p *ScanProgress) {
			p.ProjectsFound = len(allProjects)
			p.RootsDone = i + 1
		})
	}

	data := &ScanData{
		GeneratedAt: started,
		Roots:       make([]RootInfo, len(roots)),
		Projects:    allProjects,
		Sessions:    []Session{},
	}
	for i, root := range roots {
		data.Roots[i] = RootInfo{Path: root}
	}

	var totalFiles, totalBytes int64
	for i := range data.Projects {
		if ctx.Err() != nil {
			a.finishScanCancelled()
			return
		}
		projectPath := data.Projects[i].Path
		a.updateScan(func(p *ScanProgress) {
			p.Phase = "sizes"
			p.Current = projectPath
		})
		bytes, files, lastChange, scanErrors := measureDir(ctx, projectPath)
		if ctx.Err() != nil {
			a.finishScanCancelled()
			return
		}
		if lastChange > data.Projects[i].LastChange {
			data.Projects[i].LastChange = lastChange
		}
		data.Projects[i].Bytes = bytes
		data.Projects[i].Files = files
		data.Projects[i].ScanErrors = scanErrors
		totalFiles += files
		totalBytes += bytes
		a.updateScan(func(p *ScanProgress) {
			p.FilesScanned += files
			p.BytesScanned += bytes
		})
	}

	if ctx.Err() != nil {
		a.finishScanCancelled()
		return
	}
	a.updateScan(func(p *ScanProgress) {
		p.Phase = "sessions"
		p.Current = "本地会话库（可选）"
	})
	data.Sessions = collectSessions(ctx, defaultSessionAdapters(sessionDirs), nowMs())
	if ctx.Err() != nil {
		a.finishScanCancelled()
		return
	}

	finalizeData(data, nowMs())
	data.GeneratedAt = nowMs()
	if err := writeJSONAtomic(filepath.Join(a.dataDir, "cache.json"), cacheFile{
		Version:     cacheVersion,
		Roots:       append([]string(nil), roots...),
		SessionDirs: append([]string(nil), sessionDirs...),
		Data:        data,
	}); err != nil {
		log.Printf("cache save failed: %v", err)
	}

	a.mu.Lock()
	a.data = data
	a.scanning = false
	a.cancel = nil
	a.scan = ScanProgress{
		State:         "done",
		Phase:         "done",
		RootsTotal:    len(roots),
		RootsDone:     len(roots),
		ProjectsFound: len(data.Projects),
		FilesScanned:  totalFiles,
		BytesScanned:  totalBytes,
		StartedAt:     started,
		FinishedAt:    nowMs(),
	}
	a.mu.Unlock()
	log.Printf("scan done: roots=%d projects=%d files=%d bytes=%d sessions=%d in %s",
		len(roots), len(data.Projects), totalFiles, totalBytes, len(data.Sessions),
		time.Since(time.UnixMilli(started)).Round(time.Millisecond))
}

type dirInfo struct {
	isGit      bool
	workspace  bool
	markers    []string
	tags       []string
	reasons    []string
	lastChange int64
}

func detectProjects(ctx context.Context, root string, workspaces map[string]string, now int64) []Project {
	root = filepath.Clean(root)
	var projects []Project
	projectKeys := map[string]bool{}
	registeredPaths := map[string]bool{}
	addProject := func(project Project) {
		key := pathKey(project.Path)
		if key == "" || projectKeys[key] {
			return
		}
		projectKeys[key] = true
		projects = append(projects, project)
	}
	type container struct {
		path string
		info dirInfo
	}
	var containers []container
	isRegisteredOrInside := func(path string) bool {
		for registered := range registeredPaths {
			if pathWithin(path, registered) {
				return true
			}
		}
		return false
	}
	hasRegisteredInside := func(path string) bool {
		for registered := range registeredPaths {
			if !strings.EqualFold(filepath.Clean(registered), filepath.Clean(path)) &&
				pathWithin(registered, path) {
				return true
			}
		}
		return false
	}
	addLedgerProjects := func(containerPath string) {
		for _, entry := range parseWorkspaceLedger(containerPath) {
			key := pathKey(entry.path)
			if key == "" {
				continue
			}
			registeredPaths[key] = true
			if projectKeys[key] {
				continue
			}
			info := ledgerProjectInfo(entry.path, entry.tags, workspaces)
			project := makeProject(entry.path, root, info, now)
			if entry.name != "" {
				project.Name = entry.name
			}
			if entry.description != "" {
				project.Description = entry.description
			}
			addProject(project)
		}
	}
	// A scan root can itself be a workspace container (for example selecting
	// D:\AI Work as the scan root). Its ledger entries must still be registered.
	if info, ok := classifyDir(root, workspaces); ok && info.workspace {
		addLedgerProjects(root)
	}

	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if path == root || (entry != nil && entry.IsDir()) {
				return fs.SkipDir
			}
			return nil
		}
		if path == root {
			return nil
		}
		if entry == nil {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		depth := strings.Count(rel, string(os.PathSeparator)) + 1
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if excludedDirNames[strings.ToLower(name)] || strings.HasPrefix(name, ".") {
			return fs.SkipDir
		}
		if depth > maxDetectDepth {
			return fs.SkipDir
		}
		if isUserShellDir(path) {
			if depth >= maxDetectDepth {
				return fs.SkipDir
			}
			return nil
		}
		if isRegisteredOrInside(path) {
			return fs.SkipDir
		}
		if info, ok := classifyDir(path, workspaces); ok {
			if info.workspace {
				addLedgerProjects(path)
				containers = append(containers, container{path: path, info: info})
				if depth >= maxDetectDepth {
					return fs.SkipDir
				}
				return nil
			}
			if hasRegisteredInside(path) {
				if depth >= maxDetectDepth {
					return fs.SkipDir
				}
				return nil
			}
			addProject(makeProject(path, root, info, now))
			return fs.SkipDir
		}
		if hasRegisteredInside(path) && depth < maxDetectDepth {
			return nil
		}
		if depth >= maxDetectDepth {
			return fs.SkipDir
		}
		return nil
	})

	// A workspace container (a folder with PROJECTS.md) is not itself a
	// project when it contains detected child projects. Process deepest
	// containers first so nested containers can also become projects when they
	// have no children of their own.
	sort.SliceStable(containers, func(i, j int) bool {
		return len(containers[i].path) > len(containers[j].path)
	})
	for _, item := range containers {
		hasChildProject := false
		for _, project := range projects {
			if !strings.EqualFold(filepath.Clean(project.Path), filepath.Clean(item.path)) &&
				pathWithin(project.Path, item.path) {
				hasChildProject = true
				break
			}
		}
		if !hasChildProject {
			addProject(makeProject(item.path, root, item.info, now))
		}
	}

	if len(projects) == 0 {
		if !isUserShellDir(root) {
			if info, ok := classifyDir(root, workspaces); ok {
				addProject(makeProject(root, root, info, now))
			}
		}
	}
	return projects
}

type ledgerProject struct {
	path        string
	name        string
	tags        []string
	description string
}

func parseWorkspaceLedger(containerPath string) []ledgerProject {
	entries, err := os.ReadDir(containerPath)
	if err != nil {
		return nil
	}
	ledgerPath := ""
	for _, entry := range entries {
		if !entry.IsDir() && strings.EqualFold(entry.Name(), "PROJECTS.md") {
			ledgerPath = filepath.Join(containerPath, entry.Name())
			break
		}
	}
	if ledgerPath == "" {
		return nil
	}
	raw, err := os.ReadFile(ledgerPath)
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	var result []ledgerProject
	seen := map[string]bool{}
	locationCol, aiCol, descriptionCol := -1, -1, -1
	inTable := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			inTable = false
			locationCol, aiCol, descriptionCol = -1, -1, -1
			continue
		}
		cells := splitMarkdownRow(trimmed)
		if len(cells) == 0 {
			continue
		}
		if !inTable {
			foundLocation, foundAI, foundDescription := -1, -1, -1
			for i, cell := range cells {
				lower := strings.ToLower(strings.TrimSpace(cell))
				if lower == "位置" || lower == "路径" || lower == "location" || lower == "path" {
					foundLocation = i
				}
				if strings.Contains(lower, "ai") {
					foundAI = i
				}
				if lower == "简介" || lower == "描述" || lower == "description" || lower == "desc" {
					foundDescription = i
				}
			}
			if foundLocation >= 0 {
				locationCol, aiCol, descriptionCol = foundLocation, foundAI, foundDescription
				inTable = true
			}
			continue
		}
		separator := len(cells) > 0
		for _, cell := range cells {
			value := strings.Trim(strings.TrimSpace(cell), "-: ")
			if value != "" {
				separator = false
				break
			}
		}
		if separator || locationCol < 0 || locationCol >= len(cells) {
			continue
		}
		name := strings.Trim(strings.TrimSpace(cells[0]), "*_ ")
		aiText := ""
		if aiCol >= 0 && aiCol < len(cells) {
			aiText = cells[aiCol]
		}
		description := ""
		if descriptionCol >= 0 && descriptionCol < len(cells) {
			description = strings.Trim(strings.TrimSpace(cells[descriptionCol]), "`*")
		}
		for _, token := range extractBacktickTokens(cells[locationCol]) {
			resolved, ok := resolveLedgerPath(containerPath, token)
			if !ok {
				continue
			}
			stat, err := os.Stat(resolved)
			if err != nil || !stat.IsDir() {
				continue
			}
			key := pathKey(resolved)
			if seen[key] {
				continue
			}
			seen[key] = true
			displayName := name
			if displayName == "" {
				displayName = filepath.Base(resolved)
			}
			result = append(result, ledgerProject{
				path:        resolved,
				name:        displayName,
				tags:        ledgerAITags(aiText),
				description: description,
			})
		}
	}
	return result
}

func splitMarkdownRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	trimmed = strings.TrimPrefix(trimmed, "|")
	trimmed = strings.TrimSuffix(trimmed, "|")
	parts := strings.Split(trimmed, "|")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return parts
}

func extractBacktickTokens(text string) []string {
	var out []string
	parts := strings.Split(text, "`")
	for i := 1; i < len(parts); i += 2 {
		token := strings.TrimSpace(parts[i])
		if token != "" {
			out = append(out, token)
		}
	}
	return out
}

func resolveLedgerPath(containerPath, token string) (string, bool) {
	value := strings.TrimSpace(token)
	if value == "" {
		return "", false
	}
	if strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		value = filepath.Join(home, value[2:])
	} else if !filepath.IsAbs(value) {
		value = filepath.Join(containerPath, value)
	}
	value = filepath.Clean(value)
	container := filepath.Clean(containerPath)
	if strings.EqualFold(value, container) || !pathWithin(value, container) {
		return "", false
	}
	return value, true
}

func ledgerAITags(text string) []string {
	lower := strings.ToLower(text)
	defs := []struct{ id, term string }{
		{"dsh", "dsh"},
		{"workbuddy", "workbuddy"},
		{"claudecode", "claude"},
		{"cursor", "cursor"},
		{"codex", "codex"},
		{"gemini", "gemini"},
		{"kimi", "kimi"},
		{"chatgpt", "chatgpt"},
		{"doubao", "豆包"},
		{"doubao", "doubao"},
	}
	var tags []string
	for _, def := range defs {
		if strings.Contains(lower, def.term) && !containsString(tags, def.id) {
			tags = append(tags, def.id)
		}
	}
	return tags
}

func ledgerProjectInfo(path string, ledgerTags []string, workspaces map[string]string) dirInfo {
	info, ok := classifyDir(path, workspaces)
	if !ok {
		info = dirInfo{
			markers: []string{"PROJECTS.md 项目登记"},
			reasons: []string{"PROJECTS.md 项目登记"},
		}
		if stat, err := os.Stat(path); err == nil {
			info.lastChange = stat.ModTime().UnixMilli()
		}
	} else if !containsString(info.reasons, "PROJECTS.md 项目登记") {
		info.reasons = append(info.reasons, "PROJECTS.md 项目登记")
	}
	for _, tag := range ledgerTags {
		if !containsString(info.tags, tag) {
			info.tags = append(info.tags, tag)
		}
		label := aiTagLabels[tag]
		if label == "" {
			label = tag
		}
		reason := "PROJECTS.md 登记：" + label
		if !containsString(info.reasons, reason) {
			info.reasons = append(info.reasons, reason)
		}
	}
	return info
}

func isUserShellDir(path string) bool {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return false
	}
	return isUserShellDirWithHome(path, home)
}

func isUserShellDirWithHome(path, home string) bool {
	cleanPath := filepath.Clean(path)
	cleanHome := filepath.Clean(home)
	if strings.EqualFold(cleanPath, cleanHome) {
		return true
	}
	if !strings.EqualFold(filepath.Dir(cleanPath), cleanHome) {
		return false
	}
	name := strings.ToLower(filepath.Base(cleanPath))
	if strings.HasPrefix(name, "onedrive") {
		return true
	}
	for _, shellName := range []string{
		"desktop", "documents", "downloads", "pictures", "music", "videos",
		"contacts", "favorites", "links", "saved games", "searches",
	} {
		if name == shellName {
			return true
		}
	}
	return false
}

func classifyDir(path string, workspaces map[string]string) (dirInfo, bool) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return dirInfo{}, false
	}
	names := make(map[string]string, len(entries))
	for _, entry := range entries {
		names[strings.ToLower(entry.Name())] = entry.Name()
	}
	info := dirInfo{}
	primary := false
	addMarker := func(name string) {
		if name != "" && !containsString(info.markers, name) {
			info.markers = append(info.markers, name)
		}
	}
	addTag := func(id, reason string) {
		if !containsString(info.tags, id) {
			info.tags = append(info.tags, id)
		}
		if reason != "" && !containsString(info.reasons, reason) {
			info.reasons = append(info.reasons, reason)
		}
	}
	has := func(lower string) (string, bool) {
		name, ok := names[lower]
		return name, ok
	}

	if name, ok := has(".git"); ok {
		primary = true
		info.isGit = true
		addMarker(name)
	}
	for _, lower := range []string{"projects.md", "agents.md", "claude.md"} {
		if name, ok := has(lower); ok {
			primary = true
			addMarker(name)
			if lower == "projects.md" {
				info.workspace = true
			}
		}
	}
	manifestNames := []string{
		"package.json", "pyproject.toml", "requirements.txt", "go.mod",
		"cargo.toml", "pom.xml", "build.gradle", "build.gradle.kts",
		"composer.json", "gemfile", "deno.json", "bun.lockb", "mix.exs",
	}
	for _, lower := range manifestNames {
		if name, ok := has(lower); ok {
			primary = true
			addMarker(name)
		}
	}
	for _, entry := range entries {
		lower := strings.ToLower(entry.Name())
		if strings.HasSuffix(lower, ".csproj") || strings.HasSuffix(lower, ".sln") ||
			strings.HasSuffix(lower, ".fsproj") || strings.HasSuffix(lower, ".vbproj") {
			primary = true
			addMarker(entry.Name())
		}
	}
	for _, lower := range []string{
		".claude", ".cursor", ".cursorrules", ".codex", ".workbuddy",
		".dsh", ".gemini", ".kimi", ".agents",
	} {
		if name, ok := has(lower); ok {
			primary = true
			addMarker(name)
		}
	}
	if !primary {
		return dirInfo{}, false
	}
	if name, ok := has("readme.md"); ok {
		addMarker(name)
	}

	if _, ok := has("claude.md"); ok {
		addTag("claudecode", "检测到 CLAUDE.md")
	}
	if _, ok := has(".claude"); ok {
		addTag("claudecode", "检测到 .claude 目录")
	}
	if _, ok := has(".cursor"); ok {
		addTag("cursor", "检测到 .cursor 目录")
	}
	if _, ok := has(".cursorrules"); ok {
		addTag("cursor", "检测到 .cursorrules")
	}
	if _, ok := has(".codex"); ok {
		addTag("codex", "检测到 .codex 目录")
	}
	if _, ok := has(".workbuddy"); ok {
		addTag("workbuddy", "检测到 .workbuddy 目录")
	}
	if _, ok := has(".dsh"); ok {
		addTag("dsh", "检测到 .dsh 目录")
	}
	if _, ok := has(".gemini"); ok {
		addTag("gemini", "检测到 .gemini 目录")
	}
	if _, ok := has(".kimi"); ok {
		addTag("kimi", "检测到 .kimi 目录")
	}
	if _, ok := has("agents.md"); ok {
		addTag("agent", "检测到 AGENTS.md")
	}
	if _, ok := has(".agents"); ok {
		addTag("agent", "检测到 .agents 目录")
	}
	if _, ok := has("skills"); ok {
		addTag("ai-generic", "检测到 skills 目录")
	}
	if _, ok := has("prompts"); ok {
		addTag("ai-generic", "检测到 prompts 目录")
	}

	for workspacePath, title := range workspaces {
		if pathWithin(workspacePath, path) {
			reason := "DSH 工作区登记"
			if title != "" {
				reason += "：" + oneLine(title, 40)
			}
			addTag("dsh", reason)
			break
		}
	}

	if _, sdkReasons := detectAISDK(path, names); len(sdkReasons) > 0 {
		addTag("ai-sdk", strings.Join(sdkReasons, "；"))
	}

	if stat, err := os.Stat(path); err == nil {
		info.lastChange = stat.ModTime().UnixMilli()
	}
	return info, true
}

var jsAIPackages = map[string]bool{
	"openai": true, "@anthropic-ai/sdk": true, "@anthropic-ai/claude-code": true,
	"anthropic": true, "@google/generative-ai": true, "@google/genai": true,
	"ai": true, "@ai-sdk/openai": true, "@ai-sdk/anthropic": true,
	"@ai-sdk/google": true, "@ai-sdk/react": true, "langchain": true,
	"@langchain/core": true, "@langchain/openai": true, "@langchain/anthropic": true,
	"llamaindex": true, "ollama": true, "cohere-ai": true, "mistralai": true,
	"@xenova/transformers": true, "transformers": true, "replicate": true,
	"@huggingface/inference": true, "huggingface": true,
	"@modelcontextprotocol/sdk": true, "openai-edge": true,
}

var pyAIPackages = map[string]bool{
	"openai": true, "anthropic": true, "google-generativeai": true,
	"google-genai": true, "langchain": true, "langchain-core": true,
	"langchain-community": true, "langgraph": true, "llama-index": true,
	"llama-index-core": true, "ollama": true, "transformers": true,
	"sentence-transformers": true, "torch": true, "tensorflow": true,
	"vllm": true, "cohere": true, "mistralai": true, "huggingface-hub": true,
	"openai-agents": true, "crewai": true, "autogen-agentchat": true,
	"dspy": true, "litellm": true, "pydantic-ai": true, "smolagents": true,
}

var goAIModules = []string{
	"github.com/sashabaranov/go-openai",
	"github.com/openai/",
	"github.com/anthropics/",
	"google.golang.org/genai",
	"github.com/ollama/ollama",
	"github.com/tmc/langchaingo",
	"github.com/cloudwego/eino",
	"github.com/mark3labs/mcp-go",
	"github.com/modelcontextprotocol/",
}

var cargoAIPackages = []string{
	"openai", "async-openai", "anthropic", "ollama", "langchain",
	"candle-core", "tokenizers", "rig-core",
}

func detectAISDK(path string, names map[string]string) ([]string, []string) {
	var namesFound []string
	var reasons []string
	seen := map[string]bool{}
	add := func(name, reason string) {
		lower := strings.ToLower(name)
		if seen[lower] {
			return
		}
		seen[lower] = true
		namesFound = append(namesFound, name)
		if reason != "" && !containsString(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	entry := func(lower string) (string, bool) {
		name, ok := names[lower]
		if !ok {
			return "", false
		}
		return filepath.Join(path, name), true
	}

	if file, ok := entry("package.json"); ok {
		if raw, err := readFileLimited(file, 512*1024); err == nil {
			var pkg struct {
				Dependencies         map[string]json.RawMessage `json:"dependencies"`
				DevDependencies      map[string]json.RawMessage `json:"devDependencies"`
				PeerDependencies     map[string]json.RawMessage `json:"peerDependencies"`
				OptionalDependencies map[string]json.RawMessage `json:"optionalDependencies"`
			}
			if json.Unmarshal(raw, &pkg) == nil {
				var matches []string
				for _, deps := range []map[string]json.RawMessage{
					pkg.Dependencies, pkg.DevDependencies, pkg.PeerDependencies, pkg.OptionalDependencies,
				} {
					for dep := range deps {
						if jsAIPackages[strings.ToLower(dep)] {
							matches = append(matches, dep)
						}
					}
				}
				sort.Strings(matches)
				if len(matches) > 0 {
					limit := matches
					if len(limit) > 4 {
						limit = limit[:4]
					}
					add("package.json 依赖 "+strings.Join(limit, ", "), "package.json 依赖："+strings.Join(limit, ", "))
				}
			}
		}
	}

	if file, ok := entry("requirements.txt"); ok {
		if raw, err := readFileLimited(file, 512*1024); err == nil {
			var matches []string
			for _, line := range strings.Split(string(raw), "\n") {
				line = strings.TrimSpace(line)
				if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
					continue
				}
				if idx := strings.IndexAny(line, "=<>!~;[ \t"); idx > 0 {
					line = line[:idx]
				}
				line = strings.ToLower(strings.TrimSpace(line))
				if pyAIPackages[line] {
					matches = append(matches, line)
				}
			}
			if len(matches) > 0 {
				sort.Strings(matches)
				if len(matches) > 4 {
					matches = matches[:4]
				}
				add("requirements.txt", "requirements.txt 依赖："+strings.Join(matches, ", "))
			}
		}
	}

	if file, ok := entry("pyproject.toml"); ok {
		if raw, err := readFileLimited(file, 512*1024); err == nil {
			lower := strings.ToLower(string(raw))
			var matches []string
			for name := range pyAIPackages {
				if strings.Contains(lower, `"`+name) || strings.Contains(lower, "'"+name) || strings.Contains(lower, " "+name+" ") {
					matches = append(matches, name)
				}
			}
			sort.Strings(matches)
			if len(matches) > 0 {
				if len(matches) > 4 {
					matches = matches[:4]
				}
				add("pyproject.toml", "pyproject.toml 提到："+strings.Join(matches, ", "))
			}
		}
	}

	if file, ok := entry("go.mod"); ok {
		if raw, err := readFileLimited(file, 512*1024); err == nil {
			lower := strings.ToLower(string(raw))
			var matches []string
			for _, module := range goAIModules {
				if strings.Contains(lower, strings.ToLower(module)) {
					matches = append(matches, module)
				}
			}
			if len(matches) > 0 {
				if len(matches) > 4 {
					matches = matches[:4]
				}
				add("go.mod", "go.mod 依赖："+strings.Join(matches, ", "))
			}
		}
	}

	if file, ok := entry("cargo.toml"); ok {
		if raw, err := readFileLimited(file, 512*1024); err == nil {
			lower := strings.ToLower(string(raw))
			var matches []string
			for _, name := range cargoAIPackages {
				if strings.Contains(lower, name) {
					matches = append(matches, name)
				}
			}
			if len(matches) > 0 {
				if len(matches) > 4 {
					matches = matches[:4]
				}
				add("Cargo.toml", "Cargo.toml 依赖："+strings.Join(matches, ", "))
			}
		}
	}
	return namesFound, reasons
}

func measureDir(ctx context.Context, root string) (bytes, files int64, lastChange int64, scanErrors int) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			scanErrors++
			if path != root && entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry == nil {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			scanErrors++
			return nil
		}
		if mod := info.ModTime().UnixMilli(); mod > lastChange {
			lastChange = mod
		}
		if info.Mode().IsRegular() {
			bytes += info.Size()
			files++
		}
		return nil
	})
	return bytes, files, lastChange, scanErrors
}

func finalizeData(data *ScanData, now int64) {
	if data == nil {
		return
	}
	stats := Stats{StaleDays: defaultStaleDays, GeneratedAt: now}
	tagMap := map[string]*TagInfo{}
	for i := range data.Projects {
		project := &data.Projects[i]
		project.AITags = sortedTags(project.AITags)
		project.InactiveDays = daysSince(project.LastChange, now)
		project.Stale = project.InactiveDays >= defaultStaleDays
		project.IsAI = len(project.AITags) > 0
		project.AILabel = ""
		for _, id := range aiTagOrder {
			if containsString(project.AITags, id) {
				project.AILabel = aiTagLabels[id]
				break
			}
		}
		stats.ProjectCount++
		if project.IsAI {
			stats.AICount++
		} else {
			stats.UnclassifiedCount++
		}
		if project.InactiveDays >= defaultStaleDays {
			stats.StaleCount++
		}
		stats.TotalBytes += project.Bytes
		stats.TotalFiles += project.Files
		for _, id := range project.AITags {
			label := aiTagLabels[id]
			if label == "" {
				label = id
			}
			tag := tagMap[id]
			if tag == nil {
				tag = &TagInfo{ID: id, Label: label}
				tagMap[id] = tag
			}
			tag.Projects++
			tag.Bytes += project.Bytes
			tag.Files += project.Files
		}
	}
	data.Tags = make([]TagInfo, 0, len(tagMap))
	for _, id := range aiTagOrder {
		if tag := tagMap[id]; tag != nil {
			data.Tags = append(data.Tags, *tag)
		}
	}
	for i := range data.Roots {
		root := &data.Roots[i]
		root.ProjectCount = 0
		root.Bytes = 0
		root.Files = 0
		if _, err := os.Stat(root.Path); err == nil {
			root.Exists = true
		}
		for _, project := range data.Projects {
			if strings.EqualFold(filepath.Clean(project.Root), filepath.Clean(root.Path)) {
				root.ProjectCount++
				root.Bytes += project.Bytes
				root.Files += project.Files
			}
		}
	}
	data.Tools = buildTools(data.Projects)
	for i := range data.Sessions {
		data.Sessions[i].InactiveDays = daysSince(data.Sessions[i].LastActive, now)
	}
	stats.SessionCount = len(data.Sessions)
	for _, session := range data.Sessions {
		stats.SessionBytes += session.Bytes
	}
	data.Stats = stats
}

func buildTools(projects []Project) []ToolInfo {
	home, _ := os.UserHomeDir()
	appData, _ := os.UserConfigDir()
	type toolDef struct {
		id, label, note string
		paths           []string
	}
	defs := []toolDef{
		{"dsh", "DSH", "DSH 状态目录", []string{filepath.Join(home, ".dsh")}},
		{"workbuddy", "WorkBuddy", "WorkBuddy 状态目录", []string{filepath.Join(home, ".workbuddy")}},
		{"claudecode", "Claude Code", "Claude Code 状态目录", []string{filepath.Join(home, ".claude"), filepath.Join(appData, "Claude")}},
		{"cursor", "Cursor", "Cursor 状态目录", []string{filepath.Join(home, ".cursor")}},
		{"codex", "Codex", "Codex 状态目录", []string{filepath.Join(home, ".codex")}},
		{"gemini", "Gemini", "Gemini 状态目录", []string{filepath.Join(home, ".gemini")}},
		{"kimi", "Kimi", "Kimi 状态目录", []string{filepath.Join(home, ".kimi"), filepath.Join(appData, "Kimi")}},
		{"chatgpt", "ChatGPT", "ChatGPT 状态目录", []string{filepath.Join(appData, "ChatGPT")}},
		{"doubao", "豆包", "豆包状态目录", []string{filepath.Join(appData, "Doubao")}},
	}
	counts := map[string]int{}
	bytes := map[string]int64{}
	for _, project := range projects {
		for _, tag := range project.AITags {
			counts[tag]++
			bytes[tag] += project.Bytes
		}
	}
	out := make([]ToolInfo, 0, len(defs))
	for _, def := range defs {
		foundPath := ""
		for _, candidate := range def.paths {
			if candidate == "" {
				continue
			}
			if info, err := os.Stat(candidate); err == nil && info.IsDir() {
				foundPath = candidate
				break
			}
		}
		count := counts[def.id]
		if foundPath == "" && count == 0 {
			continue
		}
		out = append(out, ToolInfo{
			ID:       def.id,
			Label:    def.label,
			Path:     foundPath,
			Note:     def.note,
			Exists:   foundPath != "",
			Projects: count,
			Bytes:    bytes[def.id],
		})
	}
	return out
}

func projectID(path string) string {
	sum := sha1.Sum([]byte(strings.ToLower(filepath.Clean(path))))
	return "p-" + hex.EncodeToString(sum[:])[:12]
}

func sortedTags(tags []string) []string {
	if len(tags) == 0 {
		return []string{}
	}
	out := append([]string(nil), tags...)
	sort.SliceStable(out, func(i, j int) bool {
		return tagRank(out[i]) < tagRank(out[j])
	})
	return out
}

func tagRank(id string) int {
	for i, known := range aiTagOrder {
		if known == id {
			return i
		}
	}
	return len(aiTagOrder)
}

func daysSince(ms, now int64) int {
	if ms <= 0 {
		return 0
	}
	diff := now - ms
	if diff <= 0 {
		return 0
	}
	return int(diff / (24 * 60 * 60 * 1000))
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func rootsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(filepath.Clean(a[i]), filepath.Clean(b[i])) {
			return false
		}
	}
	return true
}

func readFileLimited(path string, max int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("文件超过大小限制（%d 字节）", max)
	}
	return data, nil
}

func oneLine(text string, max int) string {
	fields := strings.Fields(strings.TrimSpace(text))
	value := strings.Join(fields, " ")
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	if max <= 1 {
		return string(runes[:max])
	}
	return string(runes[:max-1]) + "…"
}
