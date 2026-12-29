package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type keyCheckPayload struct {
	TMDBAPIKey       string   `json:"tmdbApiKey"`
	IMDbAPIKey       string   `json:"imdbApiKey"`
	KinopoiskAPIKey  string   `json:"kinopoiskApiKey"`
	KinopoiskAPIKeys []string `json:"kinopoiskApiKeys"`
}

func (a *app) handleSettingsCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var payload keyCheckPayload
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректный запрос"})
		return
	}
	cfg := a.currentConfig()
	kpKeys := cfg.kinopoiskKeys()
	if typed := normalizeKinopoiskKeys(append(parseKinopoiskKeys(payload.KinopoiskAPIKey), payload.KinopoiskAPIKeys...)); len(typed) > 0 {
		kpKeys = normalizeKinopoiskKeys(append(kpKeys, typed...))
	}
	timeout := 12 * time.Second
	if extra := len(kpKeys) - 1; extra > 0 {
		timeout += time.Duration(extra) * 8 * time.Second
		if timeout > 40*time.Second {
			timeout = 40 * time.Second
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{
		"tmdb":      a.checkTMDBKey(ctx, firstNonEmpty(payload.TMDBAPIKey, cfg.TMDBAPIKey)),
		"imdb":      a.checkOMDbKey(ctx, firstNonEmpty(payload.IMDbAPIKey, cfg.IMDbAPIKey)),
		"kinopoisk": a.checkKinopoiskKeys(ctx, kpKeys),
	})
}

func (a *app) checkTMDBKey(ctx context.Context, key string) map[string]any {
	key = strings.TrimSpace(key)
	if key == "" {
		return keyCheckResult(false, "ключ не задан")
	}
	base := strings.TrimRight(firstNonEmpty(a.currentConfig().TMDBBaseURL, defaultTMDBAgeBaseURL), "/")
	u, headers := tmdbRequestAuth(base+"/configuration", key)
	var payload map[string]any
	if err := a.ageHTTPGet(ctx, u, headers, &payload); err != nil {
		return keyCheckResult(false, "ключ TMDB не принят")
	}
	return keyCheckResult(true, "ключ TMDB работает")
}

func (a *app) checkOMDbKey(ctx context.Context, key string) map[string]any {
	key = strings.TrimSpace(key)
	if key == "" {
		return keyCheckResult(false, "ключ не задан")
	}
	values := url.Values{}
	values.Set("apikey", key)
	values.Set("t", "Inception")
	var payload omdbResponse
	if err := a.omdbGET(ctx, values, &payload); err != nil {
		return keyCheckResult(false, "не удалось проверить ключ IMDb")
	}
	if payload.Response != "True" {
		return keyCheckResult(false, "ключ IMDb / OMDb не принят")
	}
	return keyCheckResult(true, "ключ IMDb / OMDb работает")
}

func (a *app) checkKinopoiskKey(ctx context.Context, key string) map[string]any {
	return a.checkKinopoiskKeys(ctx, parseKinopoiskKeys(key))
}

func (a *app) checkKinopoiskKeys(ctx context.Context, keys []string) map[string]any {
	keys = normalizeKinopoiskKeys(keys)
	if len(keys) == 0 {
		return keyCheckResult(false, "ключ не задан")
	}
	okCount := 0
	var lastFail string
	for _, key := range keys {
		values := url.Values{}
		values.Set("keyword", "Династия")
		values.Set("page", "1")
		var payload kinopoiskSearchResponse
		if err := a.kinopoiskGETWithKey(ctx, "/api/v2.1/films/search-by-keyword", values, key, &payload); err != nil {
			if strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "403") {
				lastFail = "ключ Кинопоиска не принят"
				continue
			}
			lastFail = "не удалось проверить ключ Кинопоиска"
			continue
		}
		okCount++
	}
	if len(keys) == 1 {
		if okCount == 1 {
			return keyCheckResult(true, "ключ Кинопоиска работает")
		}
		if lastFail == "" {
			lastFail = "ключ Кинопоиска не принят"
		}
		return keyCheckResult(false, lastFail)
	}
	if okCount == len(keys) {
		return keyCheckResult(true, "все ключи Кинопоиска работают")
	}
	if okCount > 0 {
		return keyCheckResult(true, "работают "+strconv.Itoa(okCount)+" из "+strconv.Itoa(len(keys))+" ключей Кинопоиска")
	}
	if lastFail == "" {
		lastFail = "ключи Кинопоиска не приняты"
	}
	return keyCheckResult(false, lastFail)
}

func keyCheckResult(ok bool, message string) map[string]any {
	return map[string]any{"ok": ok, "message": message}
}

func (a *app) kinopoiskGETWithKey(ctx context.Context, path string, values url.Values, key string, dest any) error {
	endpoint := strings.TrimRight(a.kinopoiskBaseURL(), "/") + path + "?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-KEY", key)
	client := a.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("kinopoisk request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("kinopoisk http %d", resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(dest)
}
