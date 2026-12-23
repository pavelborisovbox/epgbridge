package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSettingsAPIHidesSecrets(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.PortalLink = "portal::[key:live-secret]http://portal.example/api/v1/"
	a.cfg.TMDBAPIKey = "tmdb-secret"
	a.cfg.IMDbAPIKey = "imdb-secret"
	a.cfg.KinopoiskAPIKey = "kp-secret"

	req := httptest.NewRequest(http.MethodGet, "/api/settings", nil)
	rec := httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, "live-secret") || strings.Contains(body, "tmdb-secret") || strings.Contains(body, "imdb-secret") || strings.Contains(body, "kp-secret") {
		t.Fatalf("secrets leaked: %s", body)
	}
	var view map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view["portalMasked"] != "portal::[key:********]http://portal.example/api/v1/" {
		t.Fatalf("masked = %#v", view["portalMasked"])
	}
	if view["tmdbSet"] != true || view["imdbSet"] != true || view["kinopoiskSet"] != true {
		t.Fatalf("view = %#v", view)
	}
}

func TestSettingsAPISavesPortalAndKeys(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	payload := []byte(`{"portalLink":"portal::[key:new-secret]http://portal.example/api/v1/","tmdbApiKey":"tmdb-new","imdbApiKey":"imdb-new","kinopoiskApiKey":"kp-new"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/settings", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	cfg := a.currentConfig()
	if cfg.PortalLink != "portal::[key:new-secret]http://portal.example/api/v1/" {
		t.Fatalf("portal = %q", cfg.PortalLink)
	}
	if cfg.TMDBAPIKey != "tmdb-new" || cfg.IMDbAPIKey != "imdb-new" || cfg.KinopoiskAPIKey != "kp-new" {
		t.Fatalf("keys not saved")
	}
	raw, err := os.ReadFile(filepath.Join(a.cfg.DataDir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "new-secret") {
		t.Fatal("settings file missing portal link")
	}

	keep := []byte(`{"portalLink":"","tmdbApiKey":"","imdbApiKey":"","kinopoiskApiKey":""}`)
	req = httptest.NewRequest(http.MethodPost, "/api/settings", bytes.NewReader(keep))
	rec = httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	cfg = a.currentConfig()
	if cfg.TMDBAPIKey != "tmdb-new" || cfg.PortalLink == "" {
		t.Fatalf("empty save overwrote secrets: %+v", cfg)
	}
}

func TestMaskPortalLink(t *testing.T) {
	got := maskPortalLink("portal::[key:abc]http://portal.example/api/v1/")
	if got != "portal::[key:********]http://portal.example/api/v1/" {
		t.Fatalf("masked = %q", got)
	}
}
