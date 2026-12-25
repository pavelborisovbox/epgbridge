package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed web/*
var webFS embed.FS

const sessionCookie = "epgbridge_session"

func (a *app) routes(mux *http.ServeMux) {
	static, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.FS(static))))

	mux.HandleFunc("/playlist.m3u", a.handlePlaylist)
	mux.HandleFunc("/playlist.m3u8", a.handlePlaylist)
	mux.HandleFunc("/epg.xml", a.handleEPG)
	mux.HandleFunc("/epg.xml.gz", a.handleEPG)
	mux.HandleFunc("/logo/", a.handleLogo)
	mux.HandleFunc("/health", a.handleHealth)
	mux.HandleFunc("/player_api.php", a.handlePlayerAPI)
	mux.HandleFunc("/panel_api.php", a.handlePlayerAPI)
	mux.HandleFunc("/xmltv.php", a.handleXMLTV)
	mux.HandleFunc("/live/", a.handlePlayback)
	mux.HandleFunc("/timeshift/", a.handleTimeshift)
	mux.HandleFunc("/movie/", a.handlePlayback)
	mux.HandleFunc("/series/", a.handlePlayback)
	mux.HandleFunc("/uspeh/", a.handlePlayback)
	mux.HandleFunc("/kinopub/", a.handlePlayback)

	mux.HandleFunc("/login", a.handleLogin)
	mux.HandleFunc("/", a.protect(a.handleIndex))
	mux.HandleFunc("/preview", a.protect(a.handleIndex))
	mux.HandleFunc("/sources", a.protect(a.handleIndex))
	mux.HandleFunc("/library", a.protect(a.handleIndex))
	mux.HandleFunc("/output", a.protect(a.handleIndex))
	mux.HandleFunc("/api/vod", a.protect(a.handleVODStatus))
	mux.HandleFunc("/api/vod/refresh", a.protect(a.handleVODRefresh))
	mux.HandleFunc("/api/settings", a.protect(a.handleSettingsAPI))
	mux.HandleFunc("/api/settings/check", a.protect(a.handleSettingsCheck))
	mux.HandleFunc("/api/kids", a.protect(a.handleKidsAPI))
	mux.HandleFunc("/api/kinopub/auth", a.protect(a.handleKinoAuth))
	mux.HandleFunc("/api/kinopub/refresh", a.protect(a.handleKinoRefresh))
	mux.HandleFunc("/api/kinopub/backup", a.protect(a.handleKinoBackup))
	mux.HandleFunc("/api/library", a.protect(a.handleLibrary))
	mux.HandleFunc("/api/sources", a.protect(a.handleSources))
	mux.HandleFunc("/api/sources/update", a.protect(a.handleSourceUpdate))
	mux.HandleFunc("/api/sources/delete", a.protect(a.handleSourceDelete))
	mux.HandleFunc("/api/status", a.protect(a.handleStatus))
	mux.HandleFunc("/api/groups", a.protect(a.handleGroups))
	mux.HandleFunc("/api/groups/reorder", a.protect(a.handleGroupsReorder))
	mux.HandleFunc("/api/channel", a.protect(a.handleChannel))
	mux.HandleFunc("/api/channels/reorder", a.protect(a.handleChannelsReorder))
	mux.HandleFunc("/api/channels/bulk", a.protect(a.handleBulk))
	mux.HandleFunc("/api/match", a.protect(a.handleMatch))
	mux.HandleFunc("/api/autonumber", a.protect(a.handleAutoNumber))
	mux.HandleFunc("/api/epg-channels", a.protect(a.handleEPGSearch))
	mux.HandleFunc("/api/backup", a.protect(a.handleBackup))
	mux.HandleFunc("/api/refresh/playlist", a.protect(a.handleRefreshPlaylist))
	mux.HandleFunc("/api/refresh/epg", a.protect(a.handleRefreshEPG))
	mux.HandleFunc("/api/rebuild", a.protect(a.handleRebuild))
}

func (a *app) loadSecret() error {
	path := filepath.Join(a.cfg.DataDir, "session.secret")
	if data, err := os.ReadFile(path); err == nil && len(data) >= 16 {
		a.secret = data
		return nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		return err
	}
	a.secret = buf
	return nil
}

func (a *app) sessionValue() string {
	mac := hmac.New(sha256.New, a.secret)
	mac.Write([]byte(a.cfg.AdminPassword))
	return hex.EncodeToString(mac.Sum(nil))
}

func (a *app) authorized(r *http.Request) bool {
	if fromIngress(r) || a.cfg.AdminPassword == "" {
		return true
	}
	if c, err := r.Cookie(sessionCookie); err == nil && hmac.Equal([]byte(c.Value), []byte(a.sessionValue())) {
		return true
	}
	_, pass, ok := r.BasicAuth()
	return ok && pass == a.cfg.AdminPassword
}

func (a *app) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.authorized(r) {
			next(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		http.Redirect(w, r, ingressBase(r)+"login", http.StatusFound)
	}
}

func (a *app) handleLogin(w http.ResponseWriter, r *http.Request) {
	if fromIngress(r) || a.cfg.AdminPassword == "" {
		http.Redirect(w, r, ingressBase(r), http.StatusFound)
		return
	}
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("password") != a.cfg.AdminPassword {
			a.serveWeb(w, r, "login.html", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     sessionCookie,
			Value:    a.sessionValue(),
			Path:     cookiePath(r),
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   30 * 24 * 3600,
		})
		http.Redirect(w, r, ingressBase(r), http.StatusFound)
		return
	}
	a.serveWeb(w, r, "login.html", http.StatusOK)
}

func (a *app) handleIndex(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/", "/sources", "/library", "/output", "/preview":
		a.serveWeb(w, r, "index.html", http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

func (a *app) handlePreviewPage(w http.ResponseWriter, r *http.Request) {
	a.serveWeb(w, r, "preview.html", http.StatusOK)
}

func (a *app) serveWeb(w http.ResponseWriter, r *http.Request, name string, status int) {
	data, err := webFS.ReadFile("web/" + name)
	if err != nil {
		http.Error(w, "missing page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(injectBase(data, r))
}

func (a *app) handlePlaylist(w http.ResponseWriter, r *http.Request) {
	if !fileExists(a.playlistOut()) && !a.ready() {
		http.Error(w, "playlist is not ready", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "audio/x-mpegurl; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")

	if a.currentConfig().PublicURL != "" && fileExists(a.playlistOut()) {
		http.ServeFile(w, r, a.playlistOut())
		return
	}

	a.mu.RLock()
	items := a.lib.VisibleOutput(a.epgIndex, a.publicBase(r))
	a.mu.RUnlock()
	entries := make([]playlistEntry, len(items))
	for i, item := range items {
		entries[i] = item.Entry
	}
	if err := writeM3U(w, entries, a.publicBase(r)+"/epg.xml.gz"); err != nil {
		log.Printf("write playlist: %v", err)
	}
}

func (a *app) handleEPG(w http.ResponseWriter, r *http.Request) {
	if !fileExists(a.epgOut()) {
		http.Error(w, "epg is not ready", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, a.epgOut())
}

func (a *app) handleLogo(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/logo/")
	if decoded, err := url.PathUnescape(key); err == nil {
		key = decoded
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.Contains(key, "/") {
		http.NotFound(w, r)
		return
	}
	a.logos.Serve(w, r, key)
}

func (a *app) handleHealth(w http.ResponseWriter, _ *http.Request) {
	a.mu.RLock()
	st := a.status
	stats := a.lib.Stats()
	a.mu.RUnlock()
	payload := map[string]any{
		"ready":         st.Ready || fileExists(a.playlistOut()),
		"matched":       stats.Matched,
		"unmatched":     stats.Unmatched,
		"visible":       stats.Visible,
		"hidden":        stats.Hidden,
		"programmes":    st.Programmes,
		"playlistOk":    formatTime(st.PlaylistOK),
		"epgOk":         formatTime(st.EPGOK),
		"playlistError": st.PlaylistError,
		"epgError":      st.EPGError,
		"playlistNext":  formatTime(st.PlaylistNext),
		"epgNext":       formatTime(st.EPGNext),
	}
	writeJSON(w, http.StatusOK, payload)
}

func (a *app) handleLibrary(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	a.mu.RLock()
	payload := a.lib.editorPayload()
	payload["status"] = a.status
	payload["sources"] = a.sources.publicView()
	payload["publicUrl"] = a.outputPublicURL()
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, payload)
}

func (a *app) handleStatus(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	st := a.status
	stats := a.lib.Stats()
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"status": st, "stats": stats, "publicUrl": a.outputPublicURL(), "vod": a.vodStatusView()})
}

func (a *app) handleVODStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.vodStatusView())
}

func (a *app) handleVODRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if u := a.uspehSource(); u != nil {
		go u.refresh(true)
	}
	if k := a.kinoSource(); k != nil {
		go k.refreshCatalog(true)
	}
	if a.currentConfig().portalActive() {
		go func() {
			if err := a.refreshCatalog(context.Background()); err != nil {
				log.Printf("catalog refresh: %s", a.safeErr(err))
			}
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (a *app) handleGroups(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Action string `json:"action"`
		ID     string `json:"id"`
		Name   string `json:"name"`
		Hidden *bool  `json:"hidden"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	var err error
	switch req.Action {
	case "create":
		_, err = a.lib.CreateGroup(req.Name)
	case "rename":
		err = a.lib.RenameGroup(req.ID, req.Name)
	case "delete":
		err = a.lib.DeleteGroup(req.ID)
	case "hide":
		hidden := true
		if req.Hidden != nil {
			hidden = *req.Hidden
		}
		err = a.lib.HideGroup(req.ID, hidden)
	default:
		err = fmt.Errorf("unknown action")
	}
	if err == nil {
		err = a.persistLibraryLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleGroupsReorder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	err := a.lib.ReorderGroups(req.IDs)
	if err == nil {
		err = a.persistLibraryLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleChannel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Key string `json:"key"`
		channelPatch
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	err := a.lib.UpdateChannel(req.Key, req.channelPatch)
	if err == nil {
		err = a.persistLibraryLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleChannelsReorder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		GroupID string   `json:"groupId"`
		Keys    []string `json:"keys"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	err := a.lib.ReorderChannels(req.GroupID, req.Keys)
	if err == nil {
		err = a.persistLibraryLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleBulk(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Keys    []string `json:"keys"`
		Action  string   `json:"action"`
		GroupID string   `json:"groupId"`
		Mode    string   `json:"mode"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Action == "match" {
		a.runMatch(w, req.Keys, req.Mode)
		return
	}
	a.mu.Lock()
	err := a.lib.Bulk(req.Keys, req.Action, req.GroupID)
	if err == nil {
		err = a.persistLibraryLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleMatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Keys []string `json:"keys"`
		Mode string   `json:"mode"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.runMatch(w, req.Keys, req.Mode)
}

func (a *app) runMatch(w http.ResponseWriter, keys []string, mode string) {
	if mode == "" {
		mode = matchModeMissing
	}
	a.mu.Lock()
	stats := a.lib.MatchChannels(a.epgIndex, keys, mode, false)
	err := a.persistLibraryLocked()
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.mu.RLock()
	payload := a.lib.editorPayload()
	payload["status"] = a.status
	payload["sources"] = a.sources.publicView()
	payload["match"] = stats
	a.mu.RUnlock()
	writeJSON(w, http.StatusOK, payload)
}

func (a *app) handleAutoNumber(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OverwriteManual bool `json:"overwriteManual"`
	}
	_ = readJSON(r, &req)
	a.mu.Lock()
	a.lib.AutoNumber(req.OverwriteManual)
	err := a.persistLibraryLocked()
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.markOutputsDirty()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleEPGSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	a.mu.RLock()
	found := searchEPGChannels(a.epgIndex.channels, q, 30)
	a.mu.RUnlock()
	type item struct {
		ID    string   `json:"id"`
		Names []string `json:"names"`
		Icon  string   `json:"icon,omitempty"`
	}
	out := make([]item, 0, len(found))
	for _, ch := range found {
		out = append(out, item{ID: ch.ID, Names: ch.Names})
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": out})
}

func (a *app) handleSources(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.RLock()
		payload := a.sources.publicView()
		a.mu.RUnlock()
		writeJSON(w, http.StatusOK, payload)
	case http.MethodPost:
		var req struct {
			Kind string `json:"kind"`
			Name string `json:"name"`
			URL  string `json:"url"`
		}
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if req.Kind != sourceKindPlaylist && req.Kind != sourceKindEPG {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "kind must be playlist or epg"})
			return
		}
		a.mu.Lock()
		_, err := a.sources.add(req.Kind, req.Name, req.URL)
		if err == nil {
			err = a.persistSourcesLocked()
		}
		a.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if req.Kind == sourceKindEPG {
			if err := a.refreshEPG(r.Context(), false); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": a.safeErr(err), "sources": a.publicSources()})
				return
			}
			_ = a.refreshPlaylist(r.Context(), false)
		} else if err := a.refreshPlaylist(r.Context(), false); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": a.safeErr(err), "sources": a.publicSources()})
			return
		}
		a.handleLibrary(w, &http.Request{Method: http.MethodGet})
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (a *app) publicSources() map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.sources.publicView()
}

func (a *app) handleSourceUpdate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind    string `json:"kind"`
		ID      string `json:"id"`
		Name    string `json:"name"`
		URL     string `json:"url"`
		Enabled *bool  `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	err := a.sources.update(req.Kind, req.ID, req.Name, req.URL, req.Enabled)
	if err == nil {
		err = a.persistSourcesLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Kind == sourceKindEPG {
		_ = a.refreshEPG(r.Context(), false)
	}
	_ = a.refreshPlaylist(r.Context(), false)
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleSourceDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind string `json:"kind"`
		ID   string `json:"id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.mu.Lock()
	err := a.sources.remove(req.Kind, req.ID)
	if err == nil {
		err = a.persistSourcesLocked()
	}
	a.mu.Unlock()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if req.Kind == sourceKindPlaylist {
		_ = os.Remove(a.playlistCache(req.ID))
		_ = a.applyPlaylistFiles(false)
		_ = a.rebuildPlaylist()
		_ = a.rebuildEPGIfReady()
	} else {
		_ = os.Remove(a.epgCache(req.ID))
		if idx, err := a.loadEPGIndex(); err == nil {
			a.mu.Lock()
			a.epgIndex = idx
			a.mu.Unlock()
		}
		_ = a.rebuildEPG()
		_ = a.rebuildPlaylist()
	}
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleBackup(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.mu.RLock()
		defer a.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="library.json"`)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(a.lib)
	case http.MethodPost:
		defer r.Body.Close()
		data, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read failed"})
			return
		}
		var lib Library
		if err := json.Unmarshal(data, &lib); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid library.json"})
			return
		}
		lib.ensureUngrouped()
		a.mu.Lock()
		if fileExists(a.libraryPath()) {
			_ = copyFile(a.libraryPath(), a.libraryPath()+".bak")
		}
		a.lib = &lib
		err = a.persistLibraryLocked()
		a.mu.Unlock()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		a.markOutputsDirty()
		a.handleLibrary(w, &http.Request{Method: http.MethodGet})
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (a *app) handleRefreshPlaylist(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if err := a.refreshPlaylist(r.Context(), false); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": a.safeErr(err)})
		return
	}
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleRefreshEPG(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if err := a.refreshEPG(r.Context(), false); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": a.safeErr(err)})
		return
	}
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) handleRebuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	a.mu.Lock()
	a.status.EPGUpdating = true
	a.status.EPGStage = "Собираю выход для Lume"
	a.status.EPGDetail = "Пересобираю плейлист и гид после ручных правок"
	a.status.EPGPercent = -1
	a.mu.Unlock()
	go a.rebuildDirtyOutputs()
	a.handleLibrary(w, &http.Request{Method: http.MethodGet})
}

func (a *app) ready() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status.Ready || len(a.lib.Channels) > 0
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<20))
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
