package main

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
)

const (
	tokenCookieName = "asm_token"
	tokenHeaderName = "X-ASM-Token"
)

func (a *App) Routes(publicFS fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", requireJSONPost(a.handleState))
	mux.HandleFunc("/api/scan", requireJSONPost(a.handleScan))
	mux.HandleFunc("/api/scan/cancel", requireJSONPost(a.handleCancelScan))
	mux.HandleFunc("/api/trash", requireJSONPost(a.handleTrashList))
	mux.HandleFunc("/api/projects/delete", requireJSONPost(a.handleDeleteProject))
	mux.HandleFunc("/api/projects/lock", requireJSONPost(a.handleSetProjectLock))
	mux.HandleFunc("/api/trash/restore", requireJSONPost(a.handleRestoreTrash))
	mux.HandleFunc("/api/trash/delete", requireJSONPost(a.handleDeleteTrashPermanent))
	mux.HandleFunc("/api/trash/empty", requireJSONPost(a.handleEmptyTrash))
	mux.Handle("/", staticHandler(publicFS))
	return a.localRequestGuard(mux)
}

// localRequestGuard blocks DNS-rebinding and cross-origin browser attacks
// against the loopback API. Every request must target a loopback host; browser
// requests with an Origin must match that host; /api/* additionally requires
// the per-process HttpOnly session cookie (or the X-ASM-Token header used by
// local scripts/tests).
func (a *App) localRequestGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHostHeader(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "禁止的 Host"})
			return
		}
		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			parsed, err := url.Parse(origin)
			if err != nil || !strings.EqualFold(parsed.Scheme, "http") || !strings.EqualFold(parsed.Host, r.Host) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "禁止的 Origin"})
				return
			}
		}
		if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
			http.SetCookie(w, &http.Cookie{
				Name:     tokenCookieName,
				Value:    a.sessionToken,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
		}
		if strings.HasPrefix(r.URL.Path, "/api/") && !a.validSessionRequest(r) {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "未授权的本地请求"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) validSessionRequest(r *http.Request) bool {
	if a.sessionToken == "" {
		return false
	}
	candidates := []string{r.Header.Get(tokenHeaderName)}
	if cookie, err := r.Cookie(tokenCookieName); err == nil {
		candidates = append(candidates, cookie.Value)
	}
	for _, candidate := range candidates {
		if candidate != "" && subtle.ConstantTimeCompare([]byte(candidate), []byte(a.sessionToken)) == 1 {
			return true
		}
	}
	return false
}

func isLoopbackHostHeader(hostport string) bool {
	host := strings.TrimSpace(hostport)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") || host == "127.0.0.1" || host == "::1" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// requireJSONPost blocks simple cross-site form/text POSTs from other web
// origins. Browser JSON requests trigger a CORS preflight, which this local
// service does not approve; local scripts and the bundled UI send JSON.
func requireJSONPost(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			mediaType := strings.TrimSpace(strings.SplitN(r.Header.Get("Content-Type"), ";", 2)[0])
			if !strings.EqualFold(mediaType, "application/json") {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"ok": false, "error": "请求必须使用 application/json"})
				return
			}
		}
		next(w, r)
	}
}

func (a *App) handleState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 GET"})
		return
	}
	writeJSON(w, http.StatusOK, a.State())
}

func (a *App) handleScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	defer r.Body.Close()
	var payload struct {
		Roots       []string  `json:"roots"`
		SessionDirs *[]string `json:"sessionDirs"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := decoder.Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	var scanErr error
	if payload.SessionDirs != nil {
		scanErr = a.StartScanWithSessionDirs(payload.Roots, *payload.SessionDirs)
	} else {
		scanErr = a.StartScan(payload.Roots)
	}
	if err := scanErr; err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "已有扫描正在进行") {
			status = http.StatusConflict
		}
		writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "scan": a.State().Scan})
}

func (a *App) handleCancelScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	if err := a.CancelScan(); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleTrashList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 GET"})
		return
	}
	result, err := a.TrashList()
	if err != nil {
		writeOpError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func decodeBody(r *http.Request, target any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return decoder.Decode(target)
}

func writeOpError(w http.ResponseWriter, err error) {
	var failure *userOpError
	if errors.As(err, &failure) {
		writeJSON(w, failure.status, map[string]any{"ok": false, "error": failure.message})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
}

func (a *App) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var payload struct {
		ProjectID            string `json:"projectId"`
		ConfirmName          string `json:"confirmName"`
		Mode                 string `json:"mode"`
		AcknowledgePermanent bool   `json:"acknowledgePermanent"`
	}
	if err := decodeBody(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	result, err := a.DeleteProject(payload.ProjectID, payload.ConfirmName, payload.Mode, payload.AcknowledgePermanent)
	if err != nil {
		writeOpError(w, err)
		return
	}
	response := map[string]any{
		"ok":          true,
		"mode":        result.Mode,
		"projectId":   result.ProjectID,
		"projectName": result.ProjectName,
		"newPath":     result.NewPath,
	}
	if result.Trash != nil {
		response["trash"] = result.Trash
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *App) handleSetProjectLock(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var payload struct {
		ProjectID string `json:"projectId"`
		Locked    bool   `json:"locked"`
	}
	if err := decodeBody(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	if err := a.SetProjectLock(payload.ProjectID, payload.Locked); err != nil {
		writeOpError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "locked": payload.Locked})
}

func (a *App) handleRestoreTrash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var payload struct {
		ID string `json:"id"`
	}
	if err := decodeBody(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	entry, err := a.RestoreTrash(payload.ID)
	if err != nil {
		writeOpError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entry": entry})
}

func (a *App) handleDeleteTrashPermanent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var payload struct {
		ID          string `json:"id"`
		ConfirmName string `json:"confirmName"`
	}
	if err := decodeBody(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	if err := a.DeleteTrashPermanent(payload.ID, payload.ConfirmName); err != nil {
		writeOpError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *App) handleEmptyTrash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "仅支持 POST"})
		return
	}
	var payload struct {
		Confirm              string `json:"confirm"`
		AcknowledgePermanent bool   `json:"acknowledgePermanent"`
	}
	if err := decodeBody(r, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求格式无效"})
		return
	}
	removed, freed, err := a.EmptyTrash(payload.Confirm, payload.AcknowledgePermanent)
	if err != nil {
		writeOpError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed, "bytes": freed})
}

func staticHandler(publicFS fs.FS) http.Handler {
	files := http.FileServer(http.FS(publicFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
