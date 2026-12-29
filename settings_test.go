package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestKidsForeignRatingsPersistSelection(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.KidsMaxAge = 6
	a.loadLocalSettings()
	if got := a.currentConfig().kidsForeignRatings(); len(got) != 2 || got[0] != "G" || got[1] != "PG" {
		t.Fatalf("default ratings = %v", got)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"kidsForeignRatings":["PG"]}`))
	rec := httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d %s", rec.Code, rec.Body.String())
	}
	if got := a.currentConfig().kidsForeignRatings(); len(got) != 1 || got[0] != "PG" {
		t.Fatalf("saved ratings = %v", got)
	}

	b := testApp()
	b.cfg.DataDir = a.cfg.DataDir
	b.loadLocalSettings()
	if got := b.currentConfig().kidsForeignRatings(); len(got) != 1 || got[0] != "PG" {
		t.Fatalf("restored ratings = %v", got)
	}
}

func TestRefreshHoursPersistAndRejectInvalid(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.PlaylistRefreshEvery = 6 * time.Hour
	a.cfg.EPGRefreshEvery = 12 * time.Hour
	a.cfg.CatalogRefreshEvery = 12 * time.Hour
	a.cfg.KinoFreshEvery = 12 * time.Hour

	req := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"playlistRefreshHours":3,"epgRefreshHours":9,"catalogRefreshHours":24,"kinoFreshHours":6}`))
	rec := httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save status = %d %s", rec.Code, rec.Body.String())
	}
	if a.currentConfig().PlaylistRefreshEvery != 3*time.Hour || a.currentConfig().EPGRefreshEvery != 9*time.Hour || a.currentConfig().CatalogRefreshEvery != 24*time.Hour || a.currentConfig().KinoFreshEvery != 6*time.Hour {
		t.Fatalf("refresh = %s %s %s %s", a.currentConfig().PlaylistRefreshEvery, a.currentConfig().EPGRefreshEvery, a.currentConfig().CatalogRefreshEvery, a.currentConfig().KinoFreshEvery)
	}

	b := testApp()
	b.cfg.DataDir = a.cfg.DataDir
	b.cfg.PlaylistRefreshEvery = 6 * time.Hour
	b.cfg.EPGRefreshEvery = 12 * time.Hour
	b.cfg.CatalogRefreshEvery = 12 * time.Hour
	b.cfg.KinoFreshEvery = 12 * time.Hour
	b.loadLocalSettings()
	if b.cfg.PlaylistRefreshEvery != 3*time.Hour || b.cfg.EPGRefreshEvery != 9*time.Hour || b.cfg.CatalogRefreshEvery != 24*time.Hour || b.cfg.KinoFreshEvery != 6*time.Hour {
		t.Fatalf("reloaded refresh = %s %s %s %s", b.cfg.PlaylistRefreshEvery, b.cfg.EPGRefreshEvery, b.cfg.CatalogRefreshEvery, b.cfg.KinoFreshEvery)
	}

	bad := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"playlistRefreshHours":4}`))
	badRec := httptest.NewRecorder()
	a.handleSettingsAPI(badRec, bad)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("invalid hours status = %d", badRec.Code)
	}
}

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
	if view["portalConfigured"] != true || strings.Contains(body, "portal.example") || strings.Contains(body, "portal::") {
		t.Fatal("settings should only report whether VPortal is configured")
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
	if strings.Contains(rec.Body.String(), "portal.example") || strings.Contains(rec.Body.String(), "new-secret") {
		t.Fatal("save response exposed VPortal details")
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

func TestSettingsAPISavesMultipleKinopoiskKeys(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()

	req := httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"kinopoiskApiKey":"kp-one"}`))
	rec := httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first save status = %d %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"kinopoiskApiKey":"kp-two, kp-three"}`))
	rec = httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second save status = %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "kp-one") || strings.Contains(rec.Body.String(), "kp-two") {
		t.Fatal("save response exposed Kinopoisk keys")
	}
	var view map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view["kinopoiskSet"] != true || view["kinopoiskCount"] != float64(3) {
		t.Fatalf("view = %#v", view)
	}
	got := a.currentConfig().kinopoiskKeys()
	if len(got) != 3 || got[0] != "kp-one" || got[1] != "kp-two" || got[2] != "kp-three" {
		t.Fatalf("keys = %v", got)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"removeKinopoiskKeys":[1]}`))
	rec = httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	got = a.currentConfig().kinopoiskKeys()
	if len(got) != 2 || got[0] != "kp-one" || got[1] != "kp-three" {
		t.Fatalf("after remove keys = %v", got)
	}

	b := testApp()
	b.cfg.DataDir = a.cfg.DataDir
	b.loadLocalSettings()
	got = b.currentConfig().kinopoiskKeys()
	if len(got) != 2 || got[0] != "kp-one" || got[1] != "kp-three" {
		t.Fatalf("reloaded keys = %v", got)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(`{"clearKinopoisk":true}`))
	rec = httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if a.currentConfig().hasKinopoiskKey() {
		t.Fatal("clear did not remove Kinopoisk keys")
	}
}

func TestLoadLocalSettingsReadsLegacyKinopoiskKey(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(a.cfg.DataDir, "settings.json"), []byte(`{"kinopoisk_api_key":"legacy-key"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a.loadLocalSettings()
	got := a.currentConfig().kinopoiskKeys()
	if len(got) != 1 || got[0] != "legacy-key" {
		t.Fatalf("legacy keys = %v", got)
	}
}

func TestSettingsAPISavesPublicURLAndXtream(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.Listen = ":8080"
	payload := []byte(`{"publicUrl":"http://10.0.1.100:8080/","xtreamUsername":"lume","xtreamPassword":"xtream-secret"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/settings", bytes.NewReader(payload))
	rec := httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "xtream-secret") {
		t.Fatal("save response exposed Xtream password")
	}
	cfg := a.currentConfig()
	if cfg.PublicURL != "http://10.0.1.100:8080" || cfg.XtreamUsername != "lume" || cfg.XtreamPassword != "xtream-secret" {
		t.Fatalf("access settings not saved: %+v", cfg)
	}
	var view map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view["publicUrl"] != "http://10.0.1.100:8080" || view["xtreamUsername"] != "lume" || view["xtreamSet"] != true {
		t.Fatalf("view = %#v", view)
	}

	keep := []byte(`{"publicUrl":"http://10.0.1.100:8080","xtreamUsername":"lume","xtreamPassword":""}`)
	req = httptest.NewRequest(http.MethodPost, "/api/settings", bytes.NewReader(keep))
	rec = httptest.NewRecorder()
	a.handleSettingsAPI(rec, req)
	if a.currentConfig().XtreamPassword != "xtream-secret" {
		t.Fatal("empty password overwrote Xtream secret")
	}
}

func saveSwitches(t *testing.T, a *app, payload string) {
	t.Helper()
	w := httptest.NewRecorder()
	a.handleSettingsAPI(w, httptest.NewRequest(http.MethodPost, "/api/settings", strings.NewReader(payload)))
	if w.Code != http.StatusOK {
		t.Fatalf("saving source settings: %d", w.Code)
	}
}

func TestCatalogSwitches(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.PortalLink = "portal::[key:fixture]https://portal.example/"
	a.cfg.UspehURL, a.cfg.UspehToken = "https://127.0.0.1", "fixture"
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	u := &uspehClient{origin: a.cfg.UspehURL, token: a.cfg.UspehToken, ctx: ctx, stop: stop}
	u.data.channels = []uspehChannel{{ID: "456", Name: "Live"}}
	u.data.vod = &uspehVOD{movies: []movie{{ID: "789", Name: "Other", CategoryID: uspehID("category", "movie")}}}
	a.uspeh = u
	if err := a.saveCatalog(a.cat); err != nil {
		t.Fatal(err)
	}
	if len(a.xtreamMovies("")) != 2 {
		t.Fatal("both sources should be enabled by default")
	}
	saveSwitches(t, a, `{"portalEnabled":false}`)
	saveSwitches(t, a, `{}`)
	if a.uspehSource() != u || len(a.xtreamMovies("")) != 1 || len(a.xtreamCategories(true)) != 1 ||
		len(a.xtreamSeries("")) != 0 || len(a.xtreamCategories(false)) != 0 || len(a.xtreamVODInfo("101")) != 0 {
		t.Fatal("disabled VPortal still visible or affected the other catalog")
	}
	if _, err := a.seriesDetails(ctx, "202"); err == nil {
		t.Fatal("disabled series details visible")
	}
	for _, p := range []string{"/movie/portal/secret/101.m3u8", "/series/portal/secret/303.m3u8"} {
		w := httptest.NewRecorder()
		a.handlePlayback(w, httptest.NewRequest("GET", p, nil))
		if w.Code != http.StatusNotFound {
			t.Fatal("disabled playback should be unavailable")
		}
	}
	if st := a.vodStatusView(); st["movies"] != 1 || st["series"] != 0 || st["portalReady"] != false {
		t.Fatal("status includes hidden content")
	}
	saveSwitches(t, a, `{"uspehEnabled":false}`)
	if ctx.Err() == nil || a.uspehSource() != nil || len(a.xtreamMovies("")) != 0 || len(a.xtreamLiveStreams(nil, "")) != 0 {
		t.Fatal("Uspeh was not stopped and hidden")
	}
	b := testApp()
	b.cfg.DataDir = a.cfg.DataDir
	b.loadLocalSettings()
	b.loadCatalog()
	if !b.cfg.PortalDisabled || !b.cfg.UspehDisabled || b.cfg.PortalLink != a.cfg.PortalLink ||
		b.cfg.UspehToken != "fixture" || len(b.xtreamMovies("")) != 0 {
		t.Fatal("restart lost source preferences or credentials")
	}
	saveSwitches(t, b, `{"portalEnabled":true}`)
	if !b.cfg.UspehDisabled || len(b.xtreamMovies("")) != 1 || len(b.xtreamSeries("")) != 1 {
		t.Fatal("cached VPortal did not return independently")
	}
	a.client = &http.Client{}
	saveSwitches(t, a, `{"uspehEnabled":true}`)
	if a.uspehSource() == nil || a.uspehSource().snapshot().vod != u.data.vod || !a.currentConfig().PortalDisabled {
		t.Fatal("Uspeh did not retain its catalog or toggled VPortal")
	}
	saveSwitches(t, a, `{"uspehEnabled":false}`)
	saveSwitches(t, a, `{"clearUspeh":true}`)
	if a.uspeh != nil || a.currentConfig().UspehToken != "" {
		t.Fatal("removing the token must discard the paused client")
	}
}

func TestDisablePortalCancelsRefresh(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	}))
	defer server.Close()
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.PortalLink = "portal::[key:fixture]" + server.URL
	a.client = server.Client()
	done := make(chan error, 1)
	go func() { done <- a.refreshCatalog(context.Background()) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh did not start")
	}
	saveSwitches(t, a, `{"portalEnabled":false}`)
	select {
	case err := <-done:
		if err != nil || a.vod.Updating || len(a.cat.Movies) != 1 {
			t.Fatal("cancelled refresh changed cache or failed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disabling did not cancel refresh")
	}
	if err := a.refreshCatalog(context.Background()); err != nil || len(started) != 0 {
		t.Fatal("disabled refresh reached portal")
	}
}
