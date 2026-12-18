package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	maxSessionCompressedBytes int64 = 32 << 20
	maxSessionDecodedBytes    int64 = 64 << 20
	maxSessionJSONLBytes      int64 = 64 << 20
)

// SessionAdapter is the small extension point used to read a client's local
// conversation history. Each adapter owns one directory and converts its
// files into the common Session shape.
type SessionAdapter interface {
	ID() string
	Label() string
	Kind() string
	Root() string
	Builtin() bool
	Scan(ctx context.Context, now int64) ([]Session, error)
}

type SessionSourceInfo struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	Builtin bool   `json:"builtin"`
	Exists  bool   `json:"exists"`
}

type dshSessionAdapter struct {
	home string
}

func newDSHSessionAdapter(home string) SessionAdapter {
	return dshSessionAdapter{home: home}
}

func (a dshSessionAdapter) ID() string    { return "dsh" }
func (a dshSessionAdapter) Label() string { return "DSH" }
func (a dshSessionAdapter) Kind() string  { return "dsh" }
func (a dshSessionAdapter) Root() string  { return filepath.Join(a.home, "sessions") }
func (a dshSessionAdapter) Builtin() bool { return true }
func (a dshSessionAdapter) Scan(ctx context.Context, now int64) ([]Session, error) {
	return scanDSHDir(ctx, a.Root(), loadDSHWorkspacesFrom(a.home), now), nil
}

type workBuddySessionAdapter struct {
	root string
	id   string
	text string
	pref string
}

func newWorkBuddySessionAdapter(root, id, label, prefix string) SessionAdapter {
	return workBuddySessionAdapter{root: root, id: id, text: label, pref: prefix}
}

func (a workBuddySessionAdapter) ID() string    { return a.id }
func (a workBuddySessionAdapter) Label() string { return a.text }
func (a workBuddySessionAdapter) Kind() string  { return "workbuddy" }
func (a workBuddySessionAdapter) Root() string  { return a.root }
func (a workBuddySessionAdapter) Builtin() bool { return true }
func (a workBuddySessionAdapter) Scan(ctx context.Context, now int64) ([]Session, error) {
	sessions, err := scanWorkBuddyDir(ctx, a.root, now, a.pref)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].Source = a.id
		sessions[i].SourceLabel = a.text
	}
	return sessions, nil
}

type customSessionAdapter struct {
	root   string
	id     string
	label  string
	prefix string
}

func newCustomSessionAdapter(root string) SessionAdapter {
	key := pathKey(root)
	id := "custom:" + shortHash(key)
	return customSessionAdapter{
		root:   root,
		id:     id,
		label:  "自定义 · " + filepath.Base(filepath.Clean(root)),
		prefix: id + ":",
	}
}

func (a customSessionAdapter) ID() string    { return a.id }
func (a customSessionAdapter) Label() string { return a.label }
func (a customSessionAdapter) Kind() string  { return "auto" }
func (a customSessionAdapter) Root() string  { return a.root }
func (a customSessionAdapter) Builtin() bool { return false }
func (a customSessionAdapter) Scan(ctx context.Context, now int64) ([]Session, error) {
	sessions, err := scanCustomSessionDir(ctx, a.root, now, a.prefix)
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].Source = a.id
		sessions[i].SourceLabel = a.label
	}
	return sessions, nil
}

func workbuddyHome() string {
	if env := strings.TrimSpace(os.Getenv("WORKBUDDY_HOME")); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".workbuddy")
}

func shortHash(value string) string {
	sum := sha1.Sum([]byte(value))
	return hex.EncodeToString(sum[:])[:8]
}

// defaultSessionAdapters returns the built-in auto-detected adapters followed
// by user-configured custom directories. A configured directory may use DSH,
// WorkBuddy or generic JSONL; its format is detected per scan.
func defaultSessionAdapters(customDirs []string) []SessionAdapter {
	dsh := newDSHSessionAdapter(dshHome())
	wb := newWorkBuddySessionAdapter(
		filepath.Join(workbuddyHome(), "projects"),
		"workbuddy", "WorkBuddy", "workbuddy:",
	)
	adapters := []SessionAdapter{dsh, wb}
	builtinRoots := []string{dsh.Root(), wb.Root()}
	seen := map[string]bool{}
	for _, root := range builtinRoots {
		seen[pathKey(root)] = true
	}
	for _, raw := range customDirs {
		dir := filepath.Clean(strings.TrimSpace(raw))
		if dir == "" || dir == "." {
			continue
		}
		key := pathKey(dir)
		if key == "" || seen[key] {
			continue
		}
		overlap := false
		for _, root := range builtinRoots {
			if pathWithin(dir, root) || pathWithin(root, dir) {
				overlap = true
				break
			}
		}
		if overlap {
			continue
		}
		seen[key] = true
		adapters = append(adapters, newCustomSessionAdapter(dir))
	}
	return adapters
}

func sessionSourceInfos(adapters []SessionAdapter) []SessionSourceInfo {
	out := make([]SessionSourceInfo, 0, len(adapters))
	for _, adapter := range adapters {
		info := SessionSourceInfo{
			ID:      adapter.ID(),
			Label:   adapter.Label(),
			Kind:    adapter.Kind(),
			Path:    adapter.Root(),
			Builtin: adapter.Builtin(),
		}
		if st, err := os.Stat(adapter.Root()); err == nil && st.IsDir() {
			info.Exists = true
		}
		out = append(out, info)
	}
	return out
}

func collectSessions(ctx context.Context, adapters []SessionAdapter, now int64) []Session {
	result := make([]Session, 0)
	seen := map[string]bool{}
	for _, adapter := range adapters {
		if ctx.Err() != nil {
			break
		}
		sessions, err := adapter.Scan(ctx, now)
		if err != nil {
			log.Printf("session source %s failed: %v", adapter.ID(), err)
			continue
		}
		if ctx.Err() != nil {
			break
		}
		for _, session := range sessions {
			if session.Source == "" {
				session.Source = adapter.ID()
			}
			if session.SourceLabel == "" {
				session.SourceLabel = adapter.Label()
			}
			key := session.Source + "\x00" + session.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, session)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].LastActive > result[j].LastActive
	})
	return result
}

func scanCustomSessionDir(ctx context.Context, root string, now int64, prefix string) ([]Session, error) {
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []Session{}, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return []Session{}, nil
	}
	switch {
	case looksLikeDSHSessionsDir(root):
		sessions := scanDSHDir(ctx, root, map[string]string{}, now)
		for i := range sessions {
			if !strings.HasPrefix(sessions[i].ID, prefix) {
				sessions[i].ID = prefix + sessions[i].ID
			}
		}
		return sessions, nil
	case looksLikeWorkBuddyDir(root):
		return scanWorkBuddyDir(ctx, root, now, prefix)
	default:
		return scanGenericJSONLDir(ctx, root, now, prefix)
	}
}

func looksLikeDSHSessionsDir(root string) bool {
	workspaces, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, workspace := range workspaces {
		if !workspace.IsDir() {
			continue
		}
		sessionDirs, err := os.ReadDir(filepath.Join(root, workspace.Name()))
		if err != nil {
			continue
		}
		for _, sessionDir := range sessionDirs {
			if !sessionDir.IsDir() {
				continue
			}
			if _, err := os.Stat(filepath.Join(root, workspace.Name(), sessionDir.Name(), "session.v4.jsonl.zstd")); err == nil {
				return true
			}
		}
	}
	return false
}

func looksLikeWorkBuddyDir(root string) bool {
	entries, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, entry.Name()))
		if err != nil {
			continue
		}
		for _, file := range files {
			if file.IsDir() || strings.HasPrefix(file.Name(), ".") {
				continue
			}
			if strings.HasSuffix(strings.ToLower(file.Name()), ".jsonl") {
				return true
			}
		}
	}
	return false
}

func scanWorkBuddyDir(ctx context.Context, root string, now int64, prefix string) ([]Session, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return []Session{}, nil
		}
		return nil, err
	}
	sessions := make([]Session, 0)
	for _, workspaceDir := range entries {
		if ctx.Err() != nil {
			return sessions, ctx.Err()
		}
		if !workspaceDir.IsDir() || strings.HasPrefix(workspaceDir.Name(), ".") {
			continue
		}
		workspacePath := filepath.Join(root, workspaceDir.Name())
		files, err := os.ReadDir(workspacePath)
		if err != nil {
			continue
		}
		for _, file := range files {
			if ctx.Err() != nil {
				return sessions, ctx.Err()
			}
			if file.IsDir() || strings.HasPrefix(file.Name(), ".") {
				continue
			}
			if !strings.HasSuffix(strings.ToLower(file.Name()), ".jsonl") {
				continue
			}
			info, err := file.Info()
			if err != nil || info.IsDir() {
				continue
			}
			filePath := filepath.Join(workspacePath, file.Name())
			fallbackID := strings.TrimSuffix(file.Name(), filepath.Ext(file.Name()))
			sessions = append(sessions, parseJSONLSessionFile(ctx, filePath, fallbackID, info, now, prefix))
		}
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].LastActive > sessions[j].LastActive
	})
	return sessions, nil
}

func scanGenericJSONLDir(ctx context.Context, root string, now int64, prefix string) ([]Session, error) {
	paths := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			if path == root {
				return walkErr
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if path == root {
				return nil
			}
			depth := strings.Count(filepath.ToSlash(rel), "/") + 1
			if strings.HasPrefix(entry.Name(), ".") || depth > 5 {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") || entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		lower := strings.ToLower(entry.Name())
		if !strings.HasSuffix(lower, ".jsonl") && !strings.HasSuffix(lower, ".ndjson") {
			return nil
		}
		info, err := entry.Info()
		if err == nil && !info.IsDir() {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return []Session{}, nil
		}
		return nil, err
	}
	sort.Strings(paths)
	sessions := make([]Session, 0, len(paths))
	for i, filePath := range paths {
		if ctx.Err() != nil {
			return sessions, ctx.Err()
		}
		if i >= 3000 {
			break
		}
		info, err := os.Stat(filePath)
		if err != nil || info.IsDir() {
			continue
		}
		fallbackID := strings.TrimSuffix(fileInfoBase(filePath), filepath.Ext(filePath))
		sessions = append(sessions, parseJSONLSessionFile(ctx, filePath, fallbackID, info, now, prefix))
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].LastActive > sessions[j].LastActive
	})
	return sessions, nil
}

func fileInfoBase(path string) string {
	return filepath.Base(path)
}

type genericMessage struct {
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Timestamp json.RawMessage `json:"timestamp"`
	Cwd       string          `json:"cwd"`
	SessionID string          `json:"sessionId"`
}

type genericSessionEvent struct {
	Type      string          `json:"type"`
	Role      string          `json:"role"`
	Timestamp json.RawMessage `json:"timestamp"`
	Time      json.RawMessage `json:"time"`
	CreatedAt json.RawMessage `json:"createdAt"`
	Cwd       string          `json:"cwd"`
	SessionID string          `json:"sessionId"`
	AITitle   string          `json:"aiTitle"`
	Title     string          `json:"title"`
	Summary   string          `json:"summary"`
	Content   json.RawMessage `json:"content"`
	Message   *genericMessage `json:"message"`
}

type genericContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

var (
	userQueryRE      = regexp.MustCompile(`(?s)<user_query>\s*(.*?)\s*</user_query>`)
	systemReminderRE = regexp.MustCompile(`(?s)<system-reminder[^>]*>.*?</system-reminder>`)
)

func parseJSONLSessionFile(ctx context.Context, filePath, fallbackID string, info os.FileInfo, now int64, prefix string) Session {
	fallback := Session{
		ID:           prefix + fallbackID,
		Title:        "空会话",
		Workspace:    "未登记工作区",
		CreatedAt:    info.ModTime().UnixMilli(),
		LastActive:   info.ModTime().UnixMilli(),
		Bytes:        info.Size(),
		InactiveDays: daysSince(info.ModTime().UnixMilli(), now),
		SourcePath:   filePath,
	}
	if info.Size() == 0 {
		return fallback
	}
	raw, err := readFileLimited(filePath, maxSessionJSONLBytes)
	if err != nil {
		fallback.ParseError = err.Error()
		fallback.Title = "未命名会话"
		return fallback
	}

	metaID := ""
	cwd := ""
	lastTitle := ""
	firstPrompt := ""
	messages := 0
	humanMessages := 0
	var minTime, maxTime int64
	invalidLines := 0

	reader := bufio.NewReaderSize(bytes.NewReader(raw), 64*1024)
	for {
		if ctx.Err() != nil {
			fallback.ParseError = "扫描已取消"
			return fallback
		}
		line, readErr := reader.ReadBytes('\n')
		if len(line) >= 3 && line[0] == 0xEF && line[1] == 0xBB && line[2] == 0xBF {
			line = line[3:]
		}
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			var event genericSessionEvent
			if json.Unmarshal(trimmed, &event) == nil {
				stamp := eventTime(event)
				if stamp > 0 {
					if minTime == 0 || stamp < minTime {
						minTime = stamp
					}
					if stamp > maxTime {
						maxTime = stamp
					}
				}
				if event.SessionID != "" {
					metaID = event.SessionID
				} else if event.Message != nil && event.Message.SessionID != "" {
					metaID = event.Message.SessionID
				}
				if event.Cwd != "" {
					cwd = event.Cwd
				} else if event.Message != nil && event.Message.Cwd != "" {
					cwd = event.Message.Cwd
				}
				evType := strings.ToLower(strings.TrimSpace(event.Type))
				if evType == "ai-title" || evType == "session-title" || strings.Contains(evType, "title") {
					for _, candidate := range []string{event.AITitle, event.Title} {
						if title := strings.TrimSpace(candidate); title != "" {
							lastTitle = title
							break
						}
					}
				} else if evType == "summary" && strings.TrimSpace(event.Summary) != "" {
					lastTitle = strings.TrimSpace(event.Summary)
				}

				role := event.Role
				contentRaw := event.Content
				if event.Message != nil {
					if role == "" {
						role = event.Message.Role
					}
					if len(contentRaw) == 0 {
						contentRaw = event.Message.Content
					}
				}
				isMessage := false
				switch evType {
				case "message":
					isMessage = role == "user" || role == "assistant"
				case "user", "assistant":
					if role == "" {
						role = evType
					}
					isMessage = role == evType
				case "":
					isMessage = role == "user" || role == "assistant"
				}
				if !isMessage {
					continue
				}
				if role == "user" {
					cleaned := cleanUserPrompt(extractJSONContentText(contentRaw))
					if cleaned != "" {
						messages++
						humanMessages++
						if firstPrompt == "" {
							firstPrompt = oneLine(cleaned, 200)
						}
					}
				} else if role == "assistant" {
					messages++
				}
			} else {
				invalidLines++
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				fallback.ParseError = readErr.Error()
			}
			break
		}
	}

	title := lastTitle
	if title == "" && firstPrompt != "" {
		title = oneLine(firstPrompt, 48)
	}
	if title == "" {
		title = "未命名会话"
	}
	if invalidLines > 0 && fallback.ParseError == "" {
		fallback.ParseError = fmt.Sprintf("%d 行无法解析", invalidLines)
	}
	if metaID == "" {
		metaID = fallbackID
	}
	createdAt := minTime
	if createdAt == 0 {
		createdAt = info.ModTime().UnixMilli()
	}
	lastActive := maxTime
	if info.ModTime().UnixMilli() > lastActive {
		lastActive = info.ModTime().UnixMilli()
	}
	workspace := "未登记工作区"
	if cwd != "" {
		workspace = cwd
	}
	return Session{
		ID:            prefix + metaID,
		Title:         title,
		Cwd:           cwd,
		Workspace:     workspace,
		Messages:      messages,
		HumanMessages: humanMessages,
		FirstPrompt:   firstPrompt,
		CreatedAt:     createdAt,
		LastActive:    lastActive,
		Bytes:         info.Size(),
		InactiveDays:  daysSince(lastActive, now),
		ParseError:    fallback.ParseError,
		SourcePath:    filePath,
	}
}

func eventTime(event genericSessionEvent) int64 {
	for _, raw := range []json.RawMessage{event.Timestamp, event.Time, event.CreatedAt} {
		if stamp := parseJSONTime(raw); stamp > 0 {
			return stamp
		}
	}
	if event.Message != nil {
		return parseJSONTime(event.Message.Timestamp)
	}
	return 0
}

func parseJSONTime(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var number float64
	if json.Unmarshal(raw, &number) == nil {
		return normalizeTimestamp(int64(number))
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return 0
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	if number, err := strconv.ParseInt(text, 10, 64); err == nil {
		return normalizeTimestamp(number)
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed.UnixMilli()
		}
	}
	return 0
}

func normalizeTimestamp(value int64) int64 {
	if value <= 0 {
		return 0
	}
	if value < 1_000_000_000_000 {
		return value * 1000
	}
	return value
}

func extractJSONContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []genericContentPart
	if json.Unmarshal(raw, &parts) == nil {
		texts := make([]string, 0, len(parts))
		for _, part := range parts {
			kind := strings.ToLower(strings.TrimSpace(part.Type))
			if part.Text == "" {
				continue
			}
			if kind == "" || kind == "text" || kind == "input_text" || kind == "output_text" {
				texts = append(texts, part.Text)
			}
		}
		return strings.Join(texts, " ")
	}
	return ""
}

func cleanUserPrompt(text string) string {
	value := strings.TrimSpace(text)
	if value == "" {
		return ""
	}
	if match := userQueryRE.FindStringSubmatch(value); len(match) > 1 {
		value = match[1]
	}
	value = systemReminderRE.ReplaceAllString(value, " ")
	value = strings.TrimSpace(value)
	if isSystemLikeMessage(value) {
		return ""
	}
	return value
}
