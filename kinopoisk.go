package main

import (
	"strings"
	"time"
	"unicode"
)

// Kinopoisk is used only for the age check of the kids playlist and for
// validating the API key in settings. Artwork is provided by Lume itself.

const defaultKinopoiskBaseURL = "https://kinopoiskapiunofficial.tech"

const kinopoiskKeyPause = 12 * time.Hour

type kinopoiskSearchResponse struct {
	Films []kinopoiskFilm `json:"films"`
}

type kinopoiskFilm struct {
	FilmID           int    `json:"filmId"`
	NameRU           string `json:"nameRu"`
	NameEN           string `json:"nameEn"`
	NameOriginal     string `json:"nameOriginal"`
	Type             string `json:"type"`
	Year             any    `json:"year"`
	PosterURL        string `json:"posterUrl"`
	PosterURLPreview string `json:"posterUrlPreview"`
}

func (a *app) kinopoiskBaseURL() string {
	if strings.TrimSpace(a.currentConfig().KinopoiskBaseURL) != "" {
		return a.currentConfig().KinopoiskBaseURL
	}
	return defaultKinopoiskBaseURL
}

func parseKinopoiskKeys(raw string) []string {
	return normalizeKinopoiskKeys(strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || unicode.IsSpace(r)
	}))
}

func normalizeKinopoiskKeys(keys []string) []string {
	out := make([]string, 0, len(keys))
	seen := map[string]bool{}
	for _, key := range keys {
		for _, part := range parseKinopoiskKeyParts(key) {
			if seen[part] {
				continue
			}
			seen[part] = true
			out = append(out, part)
		}
	}
	return out
}

func parseKinopoiskKeyParts(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if strings.ContainsAny(raw, ",;\n\r\t ") {
		return parseKinopoiskKeys(raw)
	}
	return []string{raw}
}

func (c config) kinopoiskKeys() []string {
	if keys := normalizeKinopoiskKeys(c.KinopoiskAPIKeys); len(keys) > 0 {
		return keys
	}
	return parseKinopoiskKeys(c.KinopoiskAPIKey)
}

func (c config) hasKinopoiskKey() bool {
	return len(c.kinopoiskKeys()) > 0
}

func (c *config) setKinopoiskKeys(keys []string) {
	c.KinopoiskAPIKeys = normalizeKinopoiskKeys(keys)
	c.KinopoiskAPIKey = ""
	if len(c.KinopoiskAPIKeys) > 0 {
		c.KinopoiskAPIKey = c.KinopoiskAPIKeys[0]
	}
}

func cloneKinopoiskKeys(keys []string) []string {
	if len(keys) == 0 {
		return nil
	}
	return append([]string(nil), keys...)
}

func (a *app) readyKinopoiskKeys() []string {
	keys := a.currentConfig().kinopoiskKeys()
	if len(keys) == 0 {
		return nil
	}
	now := time.Now()
	var paused map[string]time.Time
	var rejected map[string]bool
	if a.ageRatings != nil {
		a.ageRatings.mu.RLock()
		paused = a.ageRatings.kpPausedKeys
		rejected = a.ageRatings.kpRejectedKeys
		a.ageRatings.mu.RUnlock()
	}
	out := make([]string, 0, len(keys))
	for _, key := range keys {
		if rejected[key] {
			continue
		}
		if until, ok := paused[key]; ok && now.Before(until) {
			continue
		}
		out = append(out, key)
	}
	return out
}

func kinopoiskKeysResumeAt(keys []string, paused map[string]time.Time, now time.Time) time.Time {
	if len(keys) == 0 {
		return time.Time{}
	}
	var next time.Time
	for _, key := range keys {
		until, ok := paused[key]
		if !ok || !now.Before(until) {
			return time.Time{}
		}
		if next.IsZero() || until.Before(next) {
			next = until
		}
	}
	return next
}

func (a *app) kinopoiskResumeAt() time.Time {
	keys := a.currentConfig().kinopoiskKeys()
	if len(keys) == 0 || a.ageRatings == nil {
		return time.Time{}
	}
	a.ageRatings.mu.RLock()
	paused := a.ageRatings.kpPausedKeys
	a.ageRatings.mu.RUnlock()
	return kinopoiskKeysResumeAt(keys, paused, time.Now())
}

func (a *app) pauseKinopoiskKey(key string) {
	if a.ageRatings == nil || strings.TrimSpace(key) == "" {
		return
	}
	keys := a.currentConfig().kinopoiskKeys()
	until := time.Now().Add(kinopoiskKeyPause)
	a.ageRatings.mu.Lock()
	if a.ageRatings.kpPausedKeys == nil {
		a.ageRatings.kpPausedKeys = map[string]time.Time{}
	}
	a.ageRatings.kpPausedKeys[key] = until
	a.ageRatings.kpPaused = kinopoiskKeysResumeAt(keys, a.ageRatings.kpPausedKeys, time.Now())
	a.ageRatings.mu.Unlock()
}

func (a *app) rejectKinopoiskKey(key string) {
	if a.ageRatings == nil || strings.TrimSpace(key) == "" {
		return
	}
	a.ageRatings.mu.Lock()
	if a.ageRatings.kpRejectedKeys == nil {
		a.ageRatings.kpRejectedKeys = map[string]bool{}
	}
	a.ageRatings.kpRejectedKeys[key] = true
	a.ageRatings.mu.Unlock()
}

func (a *app) resetKinopoiskRejectedKeys() {
	if a.ageRatings == nil {
		return
	}
	a.ageRatings.mu.Lock()
	a.ageRatings.kpRejectedKeys = map[string]bool{}
	a.ageRatings.mu.Unlock()
}

func removeKinopoiskKeyIndexes(keys []string, indexes []int) []string {
	if len(keys) == 0 || len(indexes) == 0 {
		return keys
	}
	drop := map[int]bool{}
	for _, idx := range indexes {
		if idx >= 0 && idx < len(keys) {
			drop[idx] = true
		}
	}
	out := make([]string, 0, len(keys))
	for i, key := range keys {
		if !drop[i] {
			out = append(out, key)
		}
	}
	return out
}
