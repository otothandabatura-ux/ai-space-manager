package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/klauspost/compress/zstd"
)

func dshHome() string {
	if env := strings.TrimSpace(os.Getenv("DSH_HOME")); env != "" {
		return env
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".dsh")
}

func loadDSHWorkspaces() map[string]string {
	return loadDSHWorkspacesFrom(dshHome())
}

func loadDSHWorkspacesFrom(home string) map[string]string {
	out := map[string]string{}
	raw, err := readFileLimited(filepath.Join(home, "storages", "workspace.json"), 2*1024*1024)
	if err != nil {
		return out
	}
	var wf struct {
		Tables struct {
			Workspaces map[string]struct {
				Path  string `json:"path"`
				Title string `json:"title"`
			} `json:"workspaces"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(raw, &wf); err != nil {
		return out
	}
	for _, workspace := range wf.Tables.Workspaces {
		pathValue := strings.TrimSpace(workspace.Path)
		if pathValue == "" {
			continue
		}
		abs, err := filepath.Abs(pathValue)
		if err != nil {
			continue
		}
		out[filepath.Clean(abs)] = strings.TrimSpace(workspace.Title)
	}
	return out
}

type rawSessionEvent struct {
	Type string          `json:"type"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

type sessionMeta struct {
	ID  string `json:"id"`
	Cwd string `json:"cwd"`
}

type sessionTitlePayload struct {
	Title string `json:"title"`
}

type messagePart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type sessionMessagePayload struct {
	Content []messagePart `json:"content"`
	Message struct {
		Content []messagePart `json:"content"`
	} `json:"message"`
}

func parseDSHSessions(now int64) []Session {
	home := dshHome()
	return scanDSHDir(context.Background(), filepath.Join(home, "sessions"), loadDSHWorkspacesFrom(home), now)
}

func scanDSHDir(ctx context.Context, root string, workspaces map[string]string, now int64) []Session {
	workspaceDirs, err := os.ReadDir(root)
	if err != nil {
		return []Session{}
	}
	var sessions []Session
	for _, workspaceDir := range workspaceDirs {
		if ctx.Err() != nil {
			return sessions
		}
		if !workspaceDir.IsDir() {
			continue
		}
		workspacePath := filepath.Join(root, workspaceDir.Name())
		sessionDirs, err := os.ReadDir(workspacePath)
		if err != nil {
			continue
		}
		for _, sessionDir := range sessionDirs {
			if ctx.Err() != nil {
				return sessions
			}
			if !sessionDir.IsDir() {
				continue
			}
			filePath := filepath.Join(workspacePath, sessionDir.Name(), "session.v4.jsonl.zstd")
			info, err := os.Stat(filePath)
			if err != nil || info.IsDir() {
				continue
			}
			session := parseSessionFile(ctx, filePath, sessionDir.Name(), info, now)
			session.Source = "dsh"
			session.SourceLabel = "DSH"
			session.SourcePath = filePath
			sessions = append(sessions, session)
		}
	}
	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].LastActive > sessions[j].LastActive
	})
	return sessions
}

func parseSessionFile(ctx context.Context, filePath, folderName string, info os.FileInfo, now int64) Session {
	fallbackID := folderName
	if !strings.HasPrefix(fallbackID, "session-") {
		fallbackID = "session-" + fallbackID
	}
	fallback := Session{
		ID:           fallbackID,
		Title:        "空会话",
		Workspace:    "未登记工作区",
		CreatedAt:    info.ModTime().UnixMilli(),
		LastActive:   info.ModTime().UnixMilli(),
		Bytes:        info.Size(),
		InactiveDays: daysSince(info.ModTime().UnixMilli(), now),
	}
	if info.Size() == 0 {
		return fallback
	}
	raw, err := readFileLimited(filePath, maxSessionCompressedBytes)
	if err != nil {
		fallback.ParseError = err.Error()
		return fallback
	}
	decoder, err := zstd.NewReader(bytes.NewReader(raw), zstd.WithDecoderConcurrency(1))
	if err != nil {
		fallback.ParseError = err.Error()
		return fallback
	}
	text, err := io.ReadAll(io.LimitReader(decoder, maxSessionDecodedBytes+1))
	decoder.Close()
	if err != nil {
		fallback.ParseError = err.Error()
		return fallback
	}
	if int64(len(text)) > maxSessionDecodedBytes {
		fallback.ParseError = "解压后内容超过 64 MB，仅解析前 64 MB"
		text = text[:maxSessionDecodedBytes]
	}

	metaID := ""
	cwd := ""
	lastTitle := ""
	firstPrompt := ""
	lastEventTime := int64(0)
	firstCreated := int64(0)
	messages := 0
	humanMessages := 0

	reader := bufio.NewReaderSize(bytes.NewReader(text), 64*1024)
	for {
		if ctx.Err() != nil {
			fallback.ParseError = "扫描已取消"
			return fallback
		}
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				var event rawSessionEvent
				if json.Unmarshal(trimmed, &event) == nil {
					if event.Time > lastEventTime {
						lastEventTime = event.Time
					}
					if firstCreated == 0 && event.Time > 0 {
						firstCreated = event.Time
					}
					switch event.Type {
					case "session":
						var meta sessionMeta
						if json.Unmarshal(event.Data, &meta) == nil {
							if strings.TrimSpace(meta.ID) != "" {
								metaID = strings.TrimSpace(meta.ID)
							}
							if strings.TrimSpace(meta.Cwd) != "" {
								cwd = strings.TrimSpace(meta.Cwd)
							}
						}
					case "session/title":
						var payload sessionTitlePayload
						if json.Unmarshal(event.Data, &payload) == nil {
							if title := strings.TrimSpace(payload.Title); title != "" {
								lastTitle = title
							}
						}
					case "user/message":
						var payload sessionMessagePayload
						if json.Unmarshal(event.Data, &payload) == nil {
							textValue := extractMessageText(payload)
							if !isSystemLikeMessage(textValue) {
								messages++
								humanMessages++
								if firstPrompt == "" {
									firstPrompt = oneLine(textValue, 200)
								}
							}
						}
					case "assistant/message":
						messages++
					}
				}
			}
		}
		if readErr != nil {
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
	if metaID == "" {
		metaID = fallbackID
	}
	createdAt := firstCreated
	if createdAt == 0 {
		createdAt = info.ModTime().UnixMilli()
	}
	lastActive := lastEventTime
	if info.ModTime().UnixMilli() > lastActive {
		lastActive = info.ModTime().UnixMilli()
	}
	workspace := "未登记工作区"
	if cwd != "" {
		workspace = cwd
	}
	return Session{
		ID:            metaID,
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
	}
}

func extractMessageText(payload sessionMessagePayload) string {
	parts := payload.Content
	if len(parts) == 0 {
		parts = payload.Message.Content
	}
	var texts []string
	for _, part := range parts {
		if part.Type == "text" && part.Text != "" {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, " ")
}

func isSystemLikeMessage(text string) bool {
	value := strings.TrimSpace(text)
	if value == "" {
		return true
	}
	return strings.HasPrefix(value, "<system-reminder>") ||
		strings.HasPrefix(value, "Time sampled while preparing") ||
		strings.HasPrefix(value, "<acp ")
}
