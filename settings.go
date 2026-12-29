package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type localSettings struct {
	PublicURL            string    `json:"public_url,omitempty"`
	XtreamUsername       string    `json:"xtream_username,omitempty"`
	XtreamPassword       string    `json:"xtream_password,omitempty"`
	PortalLink           string    `json:"portal_link,omitempty"`
	PortalDisabled       bool      `json:"portal_disabled,omitempty"`
	UspehURL             string    `json:"uspeh_url,omitempty"`
	UspehToken           string    `json:"uspeh_token,omitempty"`
	UspehDisabled        bool      `json:"uspeh_disabled,omitempty"`
	KinoURL              string    `json:"kinopub_url,omitempty"`
	KinoClientID         string    `json:"kinopub_client_id,omitempty"`
	KinoClientSecret     string    `json:"kinopub_client_secret,omitempty"`
	KinoAccess           string    `json:"kinopub_access_token,omitempty"`
	KinoRefresh          string    `json:"kinopub_refresh_token,omitempty"`
	KinoExpiry           time.Time `json:"kinopub_expiry,omitempty"`
	KinoDisabled         bool      `json:"kinopub_disabled,omitempty"`
	KinoAutoFresh        bool      `json:"kinopub_auto_fresh,omitempty"`
	TMDBAPIKey           string    `json:"tmdb_api_key,omitempty"`
	IMDbAPIKey           string    `json:"imdb_api_key,omitempty"`
	KinopoiskAPIKey      string    `json:"kinopoisk_api_key,omitempty"`
	KinopoiskAPIKeys     []string  `json:"kinopoisk_api_keys,omitempty"`
	KidsEnabled          bool      `json:"kids_enabled,omitempty"`
	KidsUsername         string    `json:"kids_username,omitempty"`
	KidsPassword         string    `json:"kids_password,omitempty"`
	KidsMaxAge           *int      `json:"kids_max_age,omitempty"`
	KidsForeignRatings   *[]string `json:"kids_foreign_ratings,omitempty"`
	KidsTVGroups         []string  `json:"kids_tv_groups,omitempty"`
	HideAnime            bool      `json:"hide_anime,omitempty"`
	HideAnimeKids        bool      `json:"hide_anime_kids,omitempty"`
	PlaylistRefreshHours int       `json:"playlist_refresh_hours,omitempty"`
	EPGRefreshHours      int       `json:"epg_refresh_hours,omitempty"`
	CatalogRefreshHours  int       `json:"catalog_refresh_hours,omitempty"`
	KinoFreshHours       int       `json:"kinopub_fresh_hours,omitempty"`
}

type settingsPayload struct {
	PublicURL            *string  `json:"publicUrl"`
	XtreamUsername       string   `json:"xtreamUsername"`
	XtreamPassword       string   `json:"xtreamPassword"`
	KidsEnabled          *bool    `json:"kidsEnabled"`
	KidsUsername         string   `json:"kidsUsername"`
	KidsPassword         string   `json:"kidsPassword"`
	KidsMaxAge           *int     `json:"kidsMaxAge"`
	KidsForeignRatings   []string `json:"kidsForeignRatings"`
	KidsTVGroups         []string `json:"kidsTvGroups"`
	HideAnime            *bool    `json:"hideAnime"`
	HideAnimeKids        *bool    `json:"hideAnimeKids"`
	PortalLink           string   `json:"portalLink"`
	PortalEnabled        *bool    `json:"portalEnabled"`
	UspehURL             *string  `json:"uspehUrl"`
	UspehToken           string   `json:"uspehToken"`
	UspehEnabled         *bool    `json:"uspehEnabled"`
	ClearUspeh           bool     `json:"clearUspeh"`
	KinoURL              *string  `json:"kinopubUrl"`
	KinoClientID         string   `json:"kinopubClientId"`
	KinoClientSecret     string   `json:"kinopubClientSecret"`
	KinoEnabled          *bool    `json:"kinopubEnabled"`
	KinoAutoFresh        *bool    `json:"kinopubAutoFresh"`
	ClearKino            bool     `json:"clearKinopub"`
	TMDBAPIKey           string   `json:"tmdbApiKey"`
	IMDbAPIKey           string   `json:"imdbApiKey"`
	KinopoiskAPIKey      string   `json:"kinopoiskApiKey"`
	KinopoiskAPIKeys     []string `json:"kinopoiskApiKeys"`
	RemoveKinopoiskKeys  []int    `json:"removeKinopoiskKeys"`
	ClearTMDB            bool     `json:"clearTmdb"`
	ClearIMDb            bool     `json:"clearImdb"`
	ClearKinopoisk       bool     `json:"clearKinopoisk"`
	PlaylistRefreshHours *int     `json:"playlistRefreshHours"`
	EPGRefreshHours      *int     `json:"epgRefreshHours"`
	CatalogRefreshHours  *int     `json:"catalogRefreshHours"`
	KinoFreshHours       *int     `json:"kinoFreshHours"`
}

func normalizePublicURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("укажите адрес вида http://10.0.1.100:8080")
	}
	if path := strings.Trim(u.EscapedPath(), "/"); path != "" {
		return "", errors.New("укажите адрес сервера без пути")
	}
	return u.Scheme + "://" + u.Host, nil
}

func (a *app) settingsPath() string {
	return filepath.Join(a.cfg.DataDir, "settings.json")
}

func (a *app) currentConfig() config {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	cfg := a.cfg
	cfg.KinopoiskAPIKeys = cloneKinopoiskKeys(a.cfg.KinopoiskAPIKeys)
	return cfg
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
	if origin, err := normalizePublicURL(stored.PublicURL); err == nil && origin != "" {
		a.cfg.PublicURL = origin
	}
	if strings.TrimSpace(stored.XtreamUsername) != "" {
		a.cfg.XtreamUsername = strings.TrimSpace(stored.XtreamUsername)
	}
	if stored.XtreamPassword != "" {
		a.cfg.XtreamPassword = stored.XtreamPassword
	}
	if strings.TrimSpace(stored.PortalLink) != "" {
		a.cfg.PortalLink = strings.TrimSpace(stored.PortalLink)
	}
	a.cfg.PortalDisabled = stored.PortalDisabled
	a.cfg.UspehDisabled = stored.UspehDisabled
	if origin, err := normalizeUspehURL(stored.UspehURL); err == nil {
		a.cfg.UspehURL = origin
		a.cfg.UspehToken = strings.TrimSpace(stored.UspehToken)
	}
	a.cfg.KinoDisabled = stored.KinoDisabled
	a.cfg.KinoAutoFresh = stored.KinoAutoFresh
	if origin, err := normalizeKinoURL(stored.KinoURL); err == nil {
		a.cfg.KinoURL = origin
	}
	a.cfg.KinoClientID = strings.TrimSpace(stored.KinoClientID)
	a.cfg.KinoClientSecret = strings.TrimSpace(stored.KinoClientSecret)
	a.cfg.KinoAccess = strings.TrimSpace(stored.KinoAccess)
	a.cfg.KinoRefresh = strings.TrimSpace(stored.KinoRefresh)
	a.cfg.KinoExpiry = stored.KinoExpiry
	if stored.TMDBAPIKey != "" {
		a.cfg.TMDBAPIKey = strings.TrimSpace(stored.TMDBAPIKey)
	}
	if stored.IMDbAPIKey != "" {
		a.cfg.IMDbAPIKey = strings.TrimSpace(stored.IMDbAPIKey)
	}
	if keys := normalizeKinopoiskKeys(append(append([]string{}, stored.KinopoiskAPIKeys...), parseKinopoiskKeys(stored.KinopoiskAPIKey)...)); len(keys) > 0 {
		a.cfg.setKinopoiskKeys(keys)
	}
	a.cfg.KidsEnabled = stored.KidsEnabled
	a.cfg.HideAnime = stored.HideAnime
	a.cfg.HideAnimeKids = stored.HideAnimeKids
	if strings.TrimSpace(stored.KidsUsername) != "" {
		a.cfg.KidsUsername = strings.TrimSpace(stored.KidsUsername)
	}
	if stored.KidsPassword != "" {
		a.cfg.KidsPassword = stored.KidsPassword
	}
	if stored.KidsMaxAge != nil {
		a.cfg.KidsMaxAge = normalizeKidsMaxAge(*stored.KidsMaxAge)
	}
	if stored.KidsForeignRatings != nil {
		a.cfg.KidsForeignRatings = normalizeKidsForeignRatings(*stored.KidsForeignRatings)
	}
	if stored.KidsTVGroups != nil {
		a.cfg.KidsTVGroups = cleanStringList(stored.KidsTVGroups)
	}
	if hours, ok := validRefreshHours(stored.PlaylistRefreshHours); ok {
		a.cfg.PlaylistRefreshEvery = hoursDuration(hours)
	}
	if hours, ok := validRefreshHours(stored.EPGRefreshHours); ok {
		a.cfg.EPGRefreshEvery = hoursDuration(hours)
	}
	if hours, ok := validRefreshHours(stored.CatalogRefreshHours); ok {
		a.cfg.CatalogRefreshEvery = hoursDuration(hours)
	}
	if hours, ok := validRefreshHours(stored.KinoFreshHours); ok {
		a.cfg.KinoFreshEvery = hoursDuration(hours)
	}
}

func (a *app) saveLocalSettings(cfg config) error {
	maxAge := normalizeKidsMaxAge(cfg.KidsMaxAge)
	foreignRatings := cfg.kidsForeignRatings()
	stored := localSettings{
		PublicURL:            cfg.PublicURL,
		XtreamUsername:       cfg.XtreamUsername,
		XtreamPassword:       cfg.XtreamPassword,
		PortalLink:           cfg.PortalLink,
		PortalDisabled:       cfg.PortalDisabled,
		UspehURL:             cfg.UspehURL,
		UspehToken:           cfg.UspehToken,
		UspehDisabled:        cfg.UspehDisabled,
		KinoURL:              cfg.KinoURL,
		KinoClientID:         cfg.KinoClientID,
		KinoClientSecret:     cfg.KinoClientSecret,
		KinoAccess:           cfg.KinoAccess,
		KinoRefresh:          cfg.KinoRefresh,
		KinoExpiry:           cfg.KinoExpiry,
		KinoDisabled:         cfg.KinoDisabled,
		KinoAutoFresh:        cfg.KinoAutoFresh,
		TMDBAPIKey:           cfg.TMDBAPIKey,
		IMDbAPIKey:           cfg.IMDbAPIKey,
		KinopoiskAPIKey:      cfg.KinopoiskAPIKey,
		KinopoiskAPIKeys:     cfg.kinopoiskKeys(),
		KidsEnabled:          cfg.KidsEnabled,
		KidsUsername:         cfg.KidsUsername,
		KidsPassword:         cfg.KidsPassword,
		KidsMaxAge:           &maxAge,
		KidsForeignRatings:   &foreignRatings,
		KidsTVGroups:         cfg.KidsTVGroups,
		HideAnime:            cfg.HideAnime,
		HideAnimeKids:        cfg.HideAnimeKids,
		PlaylistRefreshHours: refreshHours(cfg.PlaylistRefreshEvery, 6),
		EPGRefreshHours:      refreshHours(cfg.EPGRefreshEvery, 12),
		CatalogRefreshHours:  refreshHours(cfg.CatalogRefreshEvery, 12),
		KinoFreshHours:       refreshHours(cfg.KinoFreshEvery, 12),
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
	return map[string]any{
		"publicUrl":            cfg.PublicURL,
		"xtreamUsername":       cfg.XtreamUsername,
		"xtreamSet":            cfg.XtreamPassword != "",
		"portalConfigured":     cfg.PortalLink != "",
		"portalEnabled":        !cfg.PortalDisabled,
		"uspehUrl":             cfg.UspehURL,
		"uspehSet":             cfg.UspehToken != "",
		"uspehEnabled":         !cfg.UspehDisabled,
		"kinopubUrl":           cfg.KinoURL,
		"kinopubClientSet":     cfg.KinoClientID != "" && cfg.KinoClientSecret != "",
		"kinopubSet":           cfg.KinoAccess != "",
		"kinopubEnabled":       !cfg.KinoDisabled,
		"kinopubAutoFresh":     cfg.KinoAutoFresh,
		"tmdbSet":              strings.TrimSpace(cfg.TMDBAPIKey) != "",
		"imdbSet":              strings.TrimSpace(cfg.IMDbAPIKey) != "",
		"kinopoiskSet":         cfg.hasKinopoiskKey(),
		"kinopoiskCount":       len(cfg.kinopoiskKeys()),
		"kidsEnabled":          cfg.KidsEnabled,
		"kidsUsername":         firstNonEmpty(cfg.KidsUsername, "kids"),
		"kidsPasswordSet":      cfg.KidsPassword != "",
		"kidsMaxAge":           normalizeKidsMaxAge(cfg.KidsMaxAge),
		"kidsForeignRatings":   cfg.kidsForeignRatings(),
		"kidsTvGroups":         nonNilStrings(cfg.KidsTVGroups),
		"hideAnime":            cfg.HideAnime,
		"hideAnimeKids":        cfg.HideAnimeKids,
		"playlistRefreshHours": refreshHours(cfg.PlaylistRefreshEvery, 6),
		"epgRefreshHours":      refreshHours(cfg.EPGRefreshEvery, 12),
		"catalogRefreshHours":  refreshHours(cfg.CatalogRefreshEvery, 12),
		"kinoFreshHours":       refreshHours(cfg.KinoFreshEvery, 12),
	}
}

func validRefreshHours(hours int) (int, bool) {
	switch hours {
	case 1, 3, 6, 9, 12, 24:
		return hours, true
	default:
		return 0, false
	}
}

func refreshHours(every time.Duration, fallback int) int {
	hours := int(every / time.Hour)
	if hours < 1 {
		return fallback
	}
	return hours
}

func (a *app) saveSettingsAPI(w http.ResponseWriter, r *http.Request) {
	var payload settingsPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректный запрос"})
		return
	}

	token := strings.TrimSpace(payload.UspehToken)
	if !payload.ClearUspeh && (len(token) > 512 || strings.IndexFunc(token, func(r rune) bool { return r < 33 || r > 126 }) >= 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "проверьте токен Успех ТВ: введите его без пробелов"})
		return
	}
	a.cfgMu.Lock()
	next := a.cfg
	if payload.PublicURL != nil {
		origin, err := normalizePublicURL(*payload.PublicURL)
		if err != nil {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		next.PublicURL = origin
	}
	if user := strings.TrimSpace(payload.XtreamUsername); user != "" {
		next.XtreamUsername = user
	}
	applySecretUpdate(&next.XtreamPassword, payload.XtreamPassword, false)
	if next.XtreamUsername == "" {
		next.XtreamUsername = "portal"
	}
	if next.XtreamPassword == "" {
		next.XtreamPassword = "portal"
	}
	if payload.KidsEnabled != nil {
		next.KidsEnabled = *payload.KidsEnabled
	}
	if user := strings.TrimSpace(payload.KidsUsername); user != "" {
		next.KidsUsername = user
	}
	if next.KidsUsername == "" {
		next.KidsUsername = "kids"
	}
	applySecretUpdate(&next.KidsPassword, payload.KidsPassword, false)
	if payload.KidsMaxAge != nil {
		next.KidsMaxAge = normalizeKidsMaxAge(*payload.KidsMaxAge)
	}
	if payload.KidsForeignRatings != nil {
		next.KidsForeignRatings = normalizeKidsForeignRatings(payload.KidsForeignRatings)
	}
	if payload.KidsTVGroups != nil {
		next.KidsTVGroups = cleanStringList(payload.KidsTVGroups)
	}
	if payload.HideAnime != nil {
		next.HideAnime = *payload.HideAnime
	}
	if payload.HideAnimeKids != nil {
		next.HideAnimeKids = *payload.HideAnimeKids
	}
	if payload.PortalEnabled != nil {
		next.PortalDisabled = !*payload.PortalEnabled
	}
	if payload.UspehEnabled != nil {
		next.UspehDisabled = !*payload.UspehEnabled
	}
	if payload.KinoEnabled != nil {
		next.KinoDisabled = !*payload.KinoEnabled
	}
	if payload.KinoAutoFresh != nil {
		next.KinoAutoFresh = *payload.KinoAutoFresh
	}
	if link := strings.TrimSpace(payload.PortalLink); link != "" {
		if _, err := parsePortalLink(link); err != nil {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ссылка портала должна быть вида portal::[key:...]http://host/api/v1/"})
			return
		}
		next.PortalLink = link
	}
	if payload.UspehURL != nil && strings.TrimSpace(*payload.UspehURL) != "" {
		origin, err := normalizeUspehURL(*payload.UspehURL)
		if err != nil {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if origin != next.UspehURL && next.UspehToken != "" && token == "" && !payload.ClearUspeh {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "при смене адреса Успех ТВ введите токен заново или удалите сохранённый токен"})
			return
		}
		next.UspehURL = origin
	}
	applySecretUpdate(&next.UspehToken, token, payload.ClearUspeh)
	if next.UspehToken != "" && next.UspehURL == "" {
		a.cfgMu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "укажите адрес портала Успех ТВ"})
		return
	}
	if payload.KinoURL != nil && strings.TrimSpace(*payload.KinoURL) != "" {
		origin, err := normalizeKinoURL(*payload.KinoURL)
		if err != nil {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		next.KinoURL = origin
	}
	applySecretUpdate(&next.KinoClientID, payload.KinoClientID, payload.ClearKino)
	applySecretUpdate(&next.KinoClientSecret, payload.KinoClientSecret, payload.ClearKino)
	if payload.ClearKino {
		next.KinoAccess, next.KinoRefresh, next.KinoExpiry = "", "", time.Time{}
	}
	urlChanged := next.KinoURL != a.cfg.KinoURL && a.cfg.KinoURL != ""
	credsChanged := (next.KinoClientID != a.cfg.KinoClientID || next.KinoClientSecret != a.cfg.KinoClientSecret) &&
		(payload.KinoClientID != "" || payload.KinoClientSecret != "" || payload.ClearKino)
	if payload.ClearKino || urlChanged || credsChanged {
		next.KinoAccess, next.KinoRefresh, next.KinoExpiry = "", "", time.Time{}
	}
	kinoTouched := payload.KinoURL != nil || payload.KinoClientID != "" || payload.KinoClientSecret != "" || payload.ClearKino || payload.KinoEnabled != nil || payload.KinoAutoFresh != nil
	if kinoTouched && (next.KinoClientID != "" || next.KinoClientSecret != "" || next.KinoAccess != "") && next.KinoURL == "" {
		a.cfgMu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "укажите адрес API КиноПаб"})
		return
	}
	applySecretUpdate(&next.TMDBAPIKey, payload.TMDBAPIKey, payload.ClearTMDB)
	applySecretUpdate(&next.IMDbAPIKey, payload.IMDbAPIKey, payload.ClearIMDb)
	applyKinopoiskKeyUpdate(&next, payload)
	if payload.PlaylistRefreshHours != nil {
		hours, ok := validRefreshHours(*payload.PlaylistRefreshHours)
		if !ok {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "обновление плейлиста: выберите 1, 3, 6, 9, 12 или 24 часа"})
			return
		}
		next.PlaylistRefreshEvery = hoursDuration(hours)
	}
	if payload.EPGRefreshHours != nil {
		hours, ok := validRefreshHours(*payload.EPGRefreshHours)
		if !ok {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "обновление гида: выберите 1, 3, 6, 9, 12 или 24 часа"})
			return
		}
		next.EPGRefreshEvery = hoursDuration(hours)
	}
	if payload.CatalogRefreshHours != nil {
		hours, ok := validRefreshHours(*payload.CatalogRefreshHours)
		if !ok {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "обновление каталога: выберите 1, 3, 6, 9, 12 или 24 часа"})
			return
		}
		next.CatalogRefreshEvery = hoursDuration(hours)
	}
	if payload.KinoFreshHours != nil {
		hours, ok := validRefreshHours(*payload.KinoFreshHours)
		if !ok {
			a.cfgMu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "обновление новинок: выберите 1, 3, 6, 9, 12 или 24 часа"})
			return
		}
		next.KinoFreshEvery = hoursDuration(hours)
	}
	if err := a.saveLocalSettings(next); err != nil {
		a.cfgMu.Unlock()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "не удалось сохранить настройки"})
		return
	}
	portalChanged := next.PortalLink != a.cfg.PortalLink || next.PortalDisabled != a.cfg.PortalDisabled
	publicChanged := next.PublicURL != a.cfg.PublicURL
	if portalChanged && a.cancelPortalRefresh != nil {
		a.cancelPortalRefresh()
	}
	a.cfg.PublicURL = next.PublicURL
	a.cfg.XtreamUsername, a.cfg.XtreamPassword = next.XtreamUsername, next.XtreamPassword
	a.cfg.KidsEnabled, a.cfg.KidsUsername, a.cfg.KidsPassword = next.KidsEnabled, next.KidsUsername, next.KidsPassword
	a.cfg.KidsMaxAge, a.cfg.KidsForeignRatings, a.cfg.KidsTVGroups = next.KidsMaxAge, next.KidsForeignRatings, next.KidsTVGroups
	a.cfg.HideAnime = next.HideAnime
	a.cfg.HideAnimeKids = next.HideAnimeKids
	a.cfg.PortalLink, a.cfg.PortalDisabled = next.PortalLink, next.PortalDisabled
	a.cfg.UspehDisabled = next.UspehDisabled
	a.cfg.UspehURL, a.cfg.UspehToken = next.UspehURL, next.UspehToken
	a.cfg.KinoDisabled = next.KinoDisabled
	a.cfg.KinoAutoFresh = next.KinoAutoFresh
	a.cfg.KinoURL = next.KinoURL
	a.cfg.KinoClientID, a.cfg.KinoClientSecret = next.KinoClientID, next.KinoClientSecret
	a.cfg.KinoAccess, a.cfg.KinoRefresh, a.cfg.KinoExpiry = next.KinoAccess, next.KinoRefresh, next.KinoExpiry
	a.cfg.TMDBAPIKey, a.cfg.IMDbAPIKey = next.TMDBAPIKey, next.IMDbAPIKey
	a.cfg.setKinopoiskKeys(next.kinopoiskKeys())
	refreshChanged := next.PlaylistRefreshEvery != a.cfg.PlaylistRefreshEvery || next.EPGRefreshEvery != a.cfg.EPGRefreshEvery || next.CatalogRefreshEvery != a.cfg.CatalogRefreshEvery || next.KinoFreshEvery != a.cfg.KinoFreshEvery
	a.cfg.PlaylistRefreshEvery = next.PlaylistRefreshEvery
	a.cfg.EPGRefreshEvery = next.EPGRefreshEvery
	a.cfg.CatalogRefreshEvery = next.CatalogRefreshEvery
	a.cfg.KinoFreshEvery = next.KinoFreshEvery
	a.configureUspehLocked()
	a.configureKinoLocked()
	a.cfgMu.Unlock()
	if refreshChanged {
		a.applyRefreshSchedule()
	}
	if publicChanged && a.lib != nil {
		go a.rebuildOutputs(true)
	}
	kinopoiskChanged := payload.ClearKinopoisk || strings.TrimSpace(payload.KinopoiskAPIKey) != "" || len(payload.KinopoiskAPIKeys) > 0 || len(payload.RemoveKinopoiskKeys) > 0
	if payload.TMDBAPIKey != "" || payload.ClearTMDB || kinopoiskChanged {
		a.kickTMDBMatch()
	}
	if payload.TMDBAPIKey != "" || kinopoiskChanged || payload.IMDbAPIKey != "" {
		a.startKidsAgeScanNow()
	}
	if portalChanged && next.portalActive() && a.client != nil {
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

func applyKinopoiskKeyUpdate(cfg *config, payload settingsPayload) {
	if payload.ClearKinopoisk {
		cfg.setKinopoiskKeys(nil)
		return
	}
	keys := removeKinopoiskKeyIndexes(cfg.kinopoiskKeys(), payload.RemoveKinopoiskKeys)
	keys = append(keys, parseKinopoiskKeys(payload.KinopoiskAPIKey)...)
	keys = append(keys, payload.KinopoiskAPIKeys...)
	cfg.setKinopoiskKeys(keys)
}
