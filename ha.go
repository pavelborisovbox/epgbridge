package main

import (
	"context"
	"encoding/json"
	"html"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type haOptions struct {
	PublicURL            string `json:"public_url"`
	AdminPassword        string `json:"admin_password"`
	PlaylistRefreshHours int    `json:"playlist_refresh_hours"`
	EPGRefreshHours      int    `json:"epg_refresh_hours"`
	PortalLink           string `json:"portal_link"`
	XtreamUsername       string `json:"xtream_username"`
	XtreamPassword       string `json:"xtream_password"`
	CatalogRefreshHours  int    `json:"catalog_refresh_hours"`
	UspehURL             string `json:"uspeh_url"`
	UspehToken           string `json:"uspeh_token"`
	KinoURL              string `json:"kinopub_url"`
	KinoClientID         string `json:"kinopub_client_id"`
	KinoClientSecret     string `json:"kinopub_client_secret"`
	TMDBAPIKey           string `json:"tmdb_api_key"`
	IMDbAPIKey           string `json:"imdb_api_key"`
	KinopoiskAPIKey      string `json:"kinopoisk_api_key"`
}

type ingressCtxKey struct{}

func applyHAOptions(cfg *config) {
	path := filepath.Join(cfg.DataDir, "options.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var opt haOptions
	if json.Unmarshal(data, &opt) != nil {
		return
	}
	if origin, err := normalizePublicURL(opt.PublicURL); err == nil && origin != "" {
		cfg.PublicURL = origin
	}
	if opt.AdminPassword != "" {
		cfg.AdminPassword = opt.AdminPassword
	}
	if opt.PlaylistRefreshHours > 0 {
		cfg.PlaylistRefreshEvery = hoursDuration(opt.PlaylistRefreshHours)
	}
	if opt.EPGRefreshHours > 0 {
		cfg.EPGRefreshEvery = hoursDuration(opt.EPGRefreshHours)
	}
	if strings.TrimSpace(opt.PortalLink) != "" {
		cfg.PortalLink = strings.TrimSpace(opt.PortalLink)
	}
	if strings.TrimSpace(opt.XtreamUsername) != "" {
		cfg.XtreamUsername = strings.TrimSpace(opt.XtreamUsername)
	}
	if opt.XtreamPassword != "" {
		cfg.XtreamPassword = opt.XtreamPassword
	}
	if opt.CatalogRefreshHours > 0 {
		cfg.CatalogRefreshEvery = hoursDuration(opt.CatalogRefreshHours)
	}
	if strings.TrimSpace(opt.TMDBAPIKey) != "" {
		cfg.TMDBAPIKey = strings.TrimSpace(opt.TMDBAPIKey)
	}
	if strings.TrimSpace(opt.IMDbAPIKey) != "" {
		cfg.IMDbAPIKey = strings.TrimSpace(opt.IMDbAPIKey)
	}
	if strings.TrimSpace(opt.KinopoiskAPIKey) != "" {
		cfg.KinopoiskAPIKey = strings.TrimSpace(opt.KinopoiskAPIKey)
	}
	if origin, err := normalizeUspehURL(opt.UspehURL); err == nil {
		cfg.UspehURL = origin
	}
	if strings.TrimSpace(opt.UspehToken) != "" {
		cfg.UspehToken = strings.TrimSpace(opt.UspehToken)
	}
	if origin, err := normalizeKinoURL(opt.KinoURL); err == nil && origin != "" {
		cfg.KinoURL = origin
	}
	if strings.TrimSpace(opt.KinoClientID) != "" {
		cfg.KinoClientID = strings.TrimSpace(opt.KinoClientID)
	}
	if opt.KinoClientSecret != "" {
		cfg.KinoClientSecret = opt.KinoClientSecret
	}
}

func hoursDuration(hours int) time.Duration {
	return time.Duration(hours) * time.Hour
}

func ingressPrefix(r *http.Request) string {
	if r == nil {
		return ""
	}
	if prefix := strings.TrimSpace(r.Header.Get("X-Forwarded-Prefix")); prefix != "" {
		return prefix
	}
	return strings.TrimSpace(r.Header.Get("X-Ingress-Path"))
}

func ingressBase(r *http.Request) string {
	return safeBasePath(ingressPrefix(r))
}

func safeBasePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" || path == "/" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsAny(path, "\"'<>\\") {
		return "/"
	}
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	return path
}

func cookiePath(r *http.Request) string {
	base := ingressBase(r)
	if base == "/" {
		return "/"
	}
	return strings.TrimSuffix(base, "/")
}

func markIngress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ingressCtxKey{}, true)))
	})
}

func fromIngress(r *http.Request) bool {
	if r == nil {
		return false
	}
	v, _ := r.Context().Value(ingressCtxKey{}).(bool)
	return v
}

func ingressGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("SUPERVISOR_TOKEN") != "" {
			host, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				host = r.RemoteAddr
			}
			if host != "172.30.32.2" {
				http.Error(w, "ingress only", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func injectBase(page []byte, r *http.Request) []byte {
	htmlPage := string(page)
	tag := `<base href="` + html.EscapeString(ingressBase(r)) + `">`
	if strings.Contains(htmlPage, "<head>") {
		htmlPage = strings.Replace(htmlPage, "<head>", "<head>\n  "+tag, 1)
	}
	return []byte(htmlPage)
}
