package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type posterCache struct {
	URLs map[string]string `json:"urls"`
}

func (a *app) posterCachePath() string {
	return filepath.Join(a.currentConfig().DataDir, "poster-resolve.json")
}

func (a *app) loadPosterCache() {
	a.posterMu.Lock()
	defer a.posterMu.Unlock()
	a.posters = &posterCache{URLs: map[string]string{}}
	data, err := os.ReadFile(a.posterCachePath())
	if err != nil {
		return
	}
	var cache posterCache
	if json.Unmarshal(data, &cache) != nil || cache.URLs == nil {
		return
	}
	a.posters = &cache
}

func (a *app) savePosterCache() error {
	if a.posters == nil {
		return nil
	}
	raw, err := json.Marshal(a.posters)
	if err != nil {
		return err
	}
	tmp := a.posterCachePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.posterCachePath())
}

func (a *app) playerImageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = preferFullKinopoiskPoster(raw)
	if !needsImageResolve(raw) {
		return raw
	}
	a.posterMu.Lock()
	if a.posters == nil {
		a.posters = &posterCache{URLs: map[string]string{}}
	}
	if resolved := a.posters.URLs[raw]; resolved != "" {
		a.posterMu.Unlock()
		return resolved
	}
	a.posterMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	resolved := a.resolveImageURL(ctx, raw)
	if resolved == "" {
		return raw
	}
	a.posterMu.Lock()
	if a.posters == nil {
		a.posters = &posterCache{URLs: map[string]string{}}
	}
	a.posters.URLs[raw] = resolved
	_ = a.savePosterCache()
	a.posterMu.Unlock()
	return resolved
}

func (a *app) resolveImageURL(ctx context.Context, raw string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Accept", "image/*,*/*")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	client := a.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.Request == nil || resp.Request.URL == nil {
		return ""
	}
	final := resp.Request.URL.String()
	if !validStreamURL(final) {
		return ""
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if contentType != "" && !strings.HasPrefix(contentType, "image/") {
		return ""
	}
	return final
}

func preferFullKinopoiskPoster(raw string) string {
	return strings.Replace(raw, "/images/posters/kp_small/", "/images/posters/kp/", 1)
}

func needsImageResolve(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Host)
	if host == "kinopoiskapiunofficial.tech" || host == "st.kp.yandex.net" {
		return true
	}
	return strings.Contains(parsed.Path, "/images/posters/kp")
}
