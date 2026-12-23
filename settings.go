package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type localSettings struct {
	PortalLink      string `json:"portal_link,omitempty"`
	TMDBAPIKey      string `json:"tmdb_api_key,omitempty"`
	IMDbAPIKey      string `json:"imdb_api_key,omitempty"`
	KinopoiskAPIKey string `json:"kinopoisk_api_key,omitempty"`
}

type settingsPayload struct {
	PortalLink      string `json:"portalLink"`
	TMDBAPIKey      string `json:"tmdbApiKey"`
	IMDbAPIKey      string `json:"imdbApiKey"`
	KinopoiskAPIKey string `json:"kinopoiskApiKey"`
	ClearTMDB       bool   `json:"clearTmdb"`
	ClearIMDb       bool   `json:"clearImdb"`
	ClearKinopoisk  bool   `json:"clearKinopoisk"`
}

func (a *app) settingsPath() string {
	return filepath.Join(a.cfg.DataDir, "settings.json")
}

func (a *app) currentConfig() config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	return a.cfg
}

func (a *app) loadLocalSettings() {
	data, err := os.ReadFile(a.settingsPath())
	if err != nil {
		return
	}
	var stored localSettings
	if json.Unmarshal(data, &stored) != nil {
		return
	}
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if strings.TrimSpace(stored.PortalLink) != "" {
		a.cfg.PortalLink = strings.TrimSpace(stored.PortalLink)
	}
	if stored.TMDBAPIKey != "" {
		a.cfg.TMDBAPIKey = strings.TrimSpace(stored.TMDBAPIKey)
	}
	if stored.IMDbAPIKey != "" {
		a.cfg.IMDbAPIKey = strings.TrimSpace(stored.IMDbAPIKey)
	}
	if stored.KinopoiskAPIKey != "" {
		a.cfg.KinopoiskAPIKey = strings.TrimSpace(stored.KinopoiskAPIKey)
	}
}

func (a *app) saveLocalSettings() error {
	cfg := a.currentConfig()
	stored := localSettings{
		PortalLink:      cfg.PortalLink,
		TMDBAPIKey:      cfg.TMDBAPIKey,
		IMDbAPIKey:      cfg.IMDbAPIKey,
		KinopoiskAPIKey: cfg.KinopoiskAPIKey,
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	tmp := a.settingsPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.settingsPath())
}

func (a *app) handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/settings" {
		http.NotFound(w, r)
		return
	}
	a.serveWeb(w, r, "settings.html", http.StatusOK)
}

func (a *app) handleSettingsAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, a.settingsView())
	case http.MethodPost:
		a.saveSettingsAPI(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) settingsView() map[string]any {
	cfg := a.currentConfig()
	host := ""
	if link, err := parsePortalLink(cfg.PortalLink); err == nil {
		host = link.URL
	}
	return map[string]any{
		"portalConfigured": cfg.PortalLink != "",
		"portalMasked":     maskPortalLink(cfg.PortalLink),
		"portalHost":       host,
		"tmdbSet":          strings.TrimSpace(cfg.TMDBAPIKey) != "",
		"imdbSet":          strings.TrimSpace(cfg.IMDbAPIKey) != "",
		"kinopoiskSet":     strings.TrimSpace(cfg.KinopoiskAPIKey) != "",
	}
}

func (a *app) saveSettingsAPI(w http.ResponseWriter, r *http.Request) {
	var payload settingsPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректный запрос"})
		return
	}

	portalChanged := false
	a.cfgMu.Lock()
	if link := strings.TrimSpace(payload.PortalLink); link != "" {
		if _, err := parsePortalLink(link); err != nil {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ссылка портала должна быть вида portal::[key:...]http://host/api/v1/"})
			return
		}
		if a.cfg.PortalLink != link {
			a.cfg.PortalLink = link
			portalChanged = true
		}
	}
	applySecretUpdate(&a.cfg.TMDBAPIKey, payload.TMDBAPIKey, payload.ClearTMDB)
	applySecretUpdate(&a.cfg.IMDbAPIKey, payload.IMDbAPIKey, payload.ClearIMDb)
	applySecretUpdate(&a.cfg.KinopoiskAPIKey, payload.KinopoiskAPIKey, payload.ClearKinopoisk)
	a.cfgMu.Unlock()

	if err := a.saveLocalSettings(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "не удалось сохранить настройки"})
		return
	}
	if portalChanged && a.client != nil {
		go func() {
			if err := a.refreshCatalog(context.Background()); err != nil {
				log.Printf("catalog refresh: %s", safeError(err))
			}
		}()
	}
	writeJSON(w, http.StatusOK, a.settingsView())
}

func applySecretUpdate(dst *string, value string, clear bool) {
	if clear {
		*dst = ""
		return
	}
	if strings.TrimSpace(value) != "" {
		*dst = strings.TrimSpace(value)
	}
}

func maskPortalLink(link string) string {
	parsed, err := parsePortalLink(link)
	if err != nil {
		return ""
	}
	return "portal::[key:********]" + parsed.URL
}
