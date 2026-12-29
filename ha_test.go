package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIngressBasePrefersForwardedPrefix(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Prefix", "/api/hassio_ingress/token")
	r.Header.Set("X-Ingress-Path", "/old")
	if got := ingressBase(r); got != "/api/hassio_ingress/token/" {
		t.Fatalf("base = %q", got)
	}
}

func TestIngressBaseFallsBackToIngressPath(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Ingress-Path", "/api/hassio_ingress/token/")
	if got := ingressBase(r); got != "/api/hassio_ingress/token/" {
		t.Fatalf("base = %q", got)
	}
}

func TestSafeBasePathRejectsInjection(t *testing.T) {
	if got := safeBasePath(`/x" onclick="alert(1)`); got != "/" {
		t.Fatalf("base = %q", got)
	}
}

func TestApplyHAOptions(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"public_url":"http://192.168.1.10:8080/","admin_password":"secret","playlist_refresh_hours":3,"epg_refresh_hours":8,"uspeh_url":"https://mag.example/","uspeh_token":"uspeh-secret","kinopub_url":"https://api.example/","kinopub_client_id":"kino-id","kinopub_client_secret":"kino-secret"}`)
	if err := os.WriteFile(filepath.Join(dir, "options.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config{DataDir: dir, PlaylistRefreshEvery: 6 * time.Hour, EPGRefreshEvery: 12 * time.Hour}
	applyHAOptions(&cfg)
	if cfg.PublicURL != "http://192.168.1.10:8080" {
		t.Fatalf("public url = %q", cfg.PublicURL)
	}
	if cfg.AdminPassword != "secret" {
		t.Fatalf("password not applied")
	}
	if cfg.PlaylistRefreshEvery != 3*time.Hour || cfg.EPGRefreshEvery != 8*time.Hour {
		t.Fatalf("refresh = %s %s", cfg.PlaylistRefreshEvery, cfg.EPGRefreshEvery)
	}
	if cfg.UspehURL != "https://mag.example" || cfg.UspehToken != "uspeh-secret" {
		t.Fatalf("uspeh options not applied")
	}
	if cfg.KinoURL != "https://api.example" || cfg.KinoClientID != "kino-id" || cfg.KinoClientSecret != "kino-secret" {
		t.Fatalf("kinopub options not applied")
	}
}

func TestApplyHAOptionsKinopoiskKeys(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"kinopoisk_api_key":"kp-one, kp-two"}`)
	if err := os.WriteFile(filepath.Join(dir, "options.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config{DataDir: dir}
	applyHAOptions(&cfg)
	got := cfg.kinopoiskKeys()
	if len(got) != 2 || got[0] != "kp-one" || got[1] != "kp-two" {
		t.Fatalf("keys = %v", got)
	}
}

func TestInjectBase(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Prefix", "/api/hassio_ingress/token")
	page := injectBase([]byte("<html><head>\n  <title>x</title></head></html>"), r)
	if !strings.Contains(string(page), `<base href="/api/hassio_ingress/token/">`) {
		t.Fatalf("page = %s", page)
	}
}

func TestHealthAlwaysOK(t *testing.T) {
	a := &app{lib: newLibrary(), sources: &SourceStore{}}
	req, _ := http.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()
	a.handleHealth(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}
