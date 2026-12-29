package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func testAgeScanApp(t *testing.T, omdbURL string, movies int) *app {
	t.Helper()
	a := testApp()
	a.cfg.IMDbAPIKey = "omdb-key"
	a.cfg.OMDbBaseURL = omdbURL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	list := make([]movie, 0, movies)
	for i := 1; i <= movies; i++ {
		list = append(list, movie{ID: string(rune('0' + i)), Name: "Мультик", Year: "2020", Genre: "Мультфильм"})
	}
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{movies: list}}}
	return a
}

func TestAgeScanOMDbQuotaPausesAndKeepsTitlesPending(t *testing.T) {
	var calls int32
	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Response":"False","Error":"Request limit reached!"}`))
	}))
	defer omdbSrv.Close()

	a := testAgeScanApp(t, omdbSrv.URL, 3)
	a.runKidsAgeScan(context.Background())

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("OMDb calls = %d, want 1 (scan must stop at the quota)", got)
	}
	for _, key := range []string{"movie:1", "movie:2", "movie:3"} {
		if _, ok := a.ageRatings.get(key); ok {
			t.Fatalf("%s was cached after a quota error, want pending", key)
		}
	}
	a.ageRatings.mu.RLock()
	paused := time.Now().Before(a.ageRatings.omdbPaused)
	a.ageRatings.mu.RUnlock()
	if !paused {
		t.Fatalf("OMDb should be paused after a quota error")
	}
}

func TestAgeScanNotFoundCachesUnknown(t *testing.T) {
	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Response": "False", "Error": "Movie not found!"})
	}))
	defer omdbSrv.Close()

	a := testAgeScanApp(t, omdbSrv.URL, 2)
	a.runKidsAgeScan(context.Background())

	for _, key := range []string{"movie:1", "movie:2"} {
		entry, ok := a.ageRatings.get(key)
		if !ok || entry.Status != ageStatusUnknown {
			t.Fatalf("%s = %+v ok=%v, want cached unknown", key, entry, ok)
		}
	}
}

func TestAgeScanStopsOnRepeatedServerErrors(t *testing.T) {
	var calls int32
	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer omdbSrv.Close()

	a := testAgeScanApp(t, omdbSrv.URL, 10)
	a.runKidsAgeScan(context.Background())

	if got := atomic.LoadInt32(&calls); got != maxTransientAgeErrors {
		t.Fatalf("OMDb calls = %d, want %d", got, maxTransientAgeErrors)
	}
	if _, ok := a.ageRatings.get("movie:1"); ok {
		t.Fatalf("title cached after server errors, want pending")
	}
	a.ageRatings.mu.RLock()
	lastErr := a.ageRatings.lastError
	a.ageRatings.mu.RUnlock()
	if lastErr == "" {
		t.Fatalf("lastError should explain the stop")
	}
	a.ageRatings.mu.RLock()
	next := a.ageRatings.nextRunAt
	a.ageRatings.mu.RUnlock()
	if next.IsZero() || !next.After(time.Now()) {
		t.Fatalf("next run = %v, want a later retry", next)
	}
}

func TestAgeScanRejectedKeyStopsWithMessage(t *testing.T) {
	var calls int32
	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Response":"False","Error":"Invalid API key!"}`))
	}))
	defer omdbSrv.Close()

	a := testAgeScanApp(t, omdbSrv.URL, 3)
	a.runKidsAgeScan(context.Background())

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("OMDb calls = %d, want 1 after a rejected key", got)
	}
	a.ageRatings.mu.RLock()
	lastErr := a.ageRatings.lastError
	a.ageRatings.mu.RUnlock()
	if lastErr == "" {
		t.Fatalf("lastError should mention the rejected key")
	}
}

func TestAgeCacheDropsLegacyUnknownOnce(t *testing.T) {
	dir := t.TempDir()
	legacy := map[string]ageRatingEntry{
		"movie:1": {Age: 6, Source: "omdb", Status: ageStatusOK, CheckedAt: time.Now()},
		"movie:2": {Age: 99, Source: "none", Status: ageStatusUnknown, CheckedAt: time.Now()},
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "age-ratings.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	s := newAgeRatingStore(dir)
	if _, ok := s.get("movie:1"); !ok {
		t.Fatalf("verified entry lost during migration")
	}
	if _, ok := s.get("movie:2"); ok {
		t.Fatalf("legacy unknown entry should be dropped")
	}

	// A new unknown written after migration must survive the next restart.
	s.set("movie:3", ageRatingEntry{Age: 99, Source: "none", Status: ageStatusUnknown, CheckedAt: time.Now()})
	s.flush()
	reopened := newAgeRatingStore(dir)
	if _, ok := reopened.get("movie:3"); !ok {
		t.Fatalf("unknown written after migration was dropped on restart")
	}
	if _, ok := reopened.get("movie:1"); !ok {
		t.Fatalf("verified entry lost on restart")
	}
}

func TestAgeScanTMDBMovieAndSeries(t *testing.T) {
	tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer eyJ.v4.token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/find/tt0099785":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"movie_results": []map[string]any{{"id": 771}},
			})
		case "/movie/771/release_dates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"iso_3166_1": "US", "release_dates": []map[string]any{{"certification": "PG"}}},
					{"iso_3166_1": "RU", "release_dates": []map[string]any{{"certification": "0+"}}},
				},
			})
		case "/search/tv":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{"id": 999}},
			})
		case "/tv/999/content_ratings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"iso_3166_1": "US", "rating": "TV-PG"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tmdbSrv.Close()

	a := testApp()
	a.cfg.TMDBAPIKey = "eyJ.v4.token"
	a.cfg.TMDBBaseURL = tmdbSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{
		data: kinoData{
			vod: &kinoVOD{
				movies: []movie{{ID: "1", Name: "Один дома", Year: "1990", Genre: "Комедия, Семейный", IMDbID: "tt0099785"}},
				series: []series{{ID: "2", Name: "Смешарики", Year: "2004", Genre: "Мультфильм"}},
			},
		},
	}

	a.runKidsAgeScan(context.Background())

	m, ok := a.ageRatings.get("movie:1")
	if !ok || m.Status != ageStatusOK || m.Source != "tmdb" || m.Age != 0 {
		t.Fatalf("movie:1 = %+v ok=%v, want tmdb age 0", m, ok)
	}
	s, ok := a.ageRatings.get("series:2")
	if !ok || s.Status != ageStatusOK || s.Source != "tmdb" || s.Age != 6 {
		t.Fatalf("series:2 = %+v ok=%v, want tmdb age 6", s, ok)
	}
}

func TestAgeScanTMDBSplitsDualTitle(t *testing.T) {
	tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			if r.URL.Query().Get("query") == "Home Alone" {
				_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"id": 771}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
			}
		case "/movie/771/release_dates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"iso_3166_1": "US", "release_dates": []map[string]any{{"certification": "PG"}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tmdbSrv.Close()

	a := testApp()
	a.cfg.TMDBAPIKey = "v3-key"
	a.cfg.TMDBBaseURL = tmdbSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{
		data: kinoData{
			vod: &kinoVOD{
				movies: []movie{{ID: "1", Name: "Один дома / Home Alone", Year: "1990", Genre: "Комедия, Семейный"}},
			},
		},
	}

	a.runKidsAgeScan(context.Background())

	m, ok := a.ageRatings.get("movie:1")
	if !ok || m.Status != ageStatusOK || m.Source != "tmdb" || m.Age != 6 {
		t.Fatalf("movie:1 = %+v ok=%v, want tmdb age 6 via split title", m, ok)
	}
}

func TestRussianKinopoiskReplacesTemporaryPG(t *testing.T) {
	var kpHits atomic.Int32
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kpHits.Add(1)
		if r.URL.Path != "/api/v2.2/films/482" {
			t.Errorf("kinopoisk path = %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"ratingAgeLimits": "age12"})
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Херши", Year: "2026", Genre: "Семейный", KinopoiskID: "482"}},
	}}}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 6, Source: "tmdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})

	a.runKidsAgeScan(context.Background())

	entry, ok := a.ageRatings.get("movie:1")
	if !ok || !ageIsRussian(entry) || entry.Age != 12 || entry.Source != "kinopoisk" {
		t.Fatalf("entry = %+v ok=%v, want Russian age 12", entry, ok)
	}
	if kpHits.Load() != 1 {
		t.Fatalf("kinopoisk calls = %d, want 1", kpHits.Load())
	}
}

func TestTMDBRussianRatingSkipsKinopoisk(t *testing.T) {
	var kpHits atomic.Int32
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kpHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer kpSrv.Close()
	tmdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/find/tt0099785":
			_ = json.NewEncoder(w).Encode(map[string]any{"movie_results": []map[string]any{{"id": 771}}})
		case "/movie/771/release_dates":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{
				{"iso_3166_1": "US", "release_dates": []map[string]any{{"certification": "PG"}}},
				{"iso_3166_1": "RU", "release_dates": []map[string]any{{"certification": "6+"}}},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer tmdbSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.TMDBAPIKey = "v3-key"
	a.cfg.TMDBBaseURL = tmdbSrv.URL
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Один дома", Year: "1990", Genre: "Семейный", IMDbID: "tt0099785", KinopoiskID: "301"}},
	}}}

	a.runKidsAgeScan(context.Background())

	entry, ok := a.ageRatings.get("movie:1")
	if !ok || !entry.Russian || entry.Country != "RU" || entry.Age != 6 || entry.Source != "tmdb" {
		t.Fatalf("entry = %+v ok=%v, want TMDB RU age 6", entry, ok)
	}
	if kpHits.Load() != 0 {
		t.Fatalf("kinopoisk calls = %d, want 0", kpHits.Load())
	}
}

func TestRussianRatingIsNotRequestedAgain(t *testing.T) {
	var kpHits atomic.Int32
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kpHits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Мультик", Year: "2020", Genre: "Мультфильм", KinopoiskID: "10"}},
	}}}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 0, Source: "kinopoisk", Country: "RU", Russian: true, RUChecked: true, Status: ageStatusOK, CheckedAt: time.Now()})

	a.runKidsAgeScan(context.Background())
	if kpHits.Load() != 0 {
		t.Fatalf("kinopoisk calls = %d, want 0", kpHits.Load())
	}
}

func TestKinopoiskLimitKeepsTemporaryRating(t *testing.T) {
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Херши", Year: "2026", Genre: "Семейный", KinopoiskID: "482"}},
	}}}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 6, Source: "tmdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})

	a.runKidsAgeScan(context.Background())

	entry, ok := a.ageRatings.get("movie:1")
	if !ok || entry.Age != 6 || entry.Source != "tmdb" || entry.RUChecked {
		t.Fatalf("temporary rating lost: %+v ok=%v", entry, ok)
	}
	a.ageRatings.mu.RLock()
	paused := time.Now().Before(a.ageRatings.kpPaused)
	a.ageRatings.mu.RUnlock()
	if !paused {
		t.Fatal("Kinopoisk should pause after the daily limit")
	}
}

func TestKinopoiskSearchRequiresTitleAndYear(t *testing.T) {
	var filmHits atomic.Int32
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2.1/films/search-by-keyword":
			_ = json.NewEncoder(w).Encode(map[string]any{"films": []map[string]any{
				{"filmId": 1, "nameRu": "Другой фильм", "nameEn": "Other", "year": "2026"},
				{"filmId": 2, "nameRu": "Херши", "nameEn": "Hershey", "year": "2020"},
			}})
		case "/api/v2.2/films/1", "/api/v2.2/films/2":
			filmHits.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]string{"ratingAgeLimits": "age18"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Херши", Year: "2026", Genre: "Семейный"}},
	}}}

	a.runKidsAgeScan(context.Background())
	if filmHits.Load() != 0 {
		t.Fatalf("film lookups = %d, want 0", filmHits.Load())
	}
	entry, ok := a.ageRatings.get("movie:1")
	if !ok || entry.Status != ageStatusUnknown {
		t.Fatalf("entry = %+v ok=%v, want unknown after a rejected search", entry, ok)
	}
}

func TestAgeCacheMarksLegacyKinopoiskAsRussian(t *testing.T) {
	dir := t.TempDir()
	raw, _ := json.Marshal(map[string]ageRatingEntry{
		ageCacheSchemaKey: {Status: ageCacheSchemaPrev, CheckedAt: time.Now()},
		"movie:1":         {Age: 6, Source: "tmdb", Status: ageStatusOK, CheckedAt: time.Now()},
		"movie:2":         {Age: 12, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()},
	})
	if err := os.WriteFile(filepath.Join(dir, "age-ratings.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	s := newAgeRatingStore(dir)
	tmdb, ok := s.get("movie:1")
	if !ok || ageIsRussian(tmdb) || tmdb.Age != 6 {
		t.Fatalf("tmdb entry = %+v ok=%v", tmdb, ok)
	}
	kp, ok := s.get("movie:2")
	if !ok || !ageIsRussian(kp) || kp.Age != 12 {
		t.Fatalf("kinopoisk entry = %+v ok=%v", kp, ok)
	}
}

func TestAgeScanBackgroundStartKeepsScheduledPause(t *testing.T) {
	a := testAgeScanApp(t, "http://127.0.0.1:1", 2)
	a.cfg.PortalDisabled = true
	a.cfg.KinopoiskAPIKey = "kp-key"
	for _, key := range []string{"movie:1", "movie:2"} {
		a.ageRatings.set(key, ageRatingEntry{Age: 6, Source: "omdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})
	}
	next := time.Now().Add(time.Hour)
	a.scheduleKidsResume(next)

	if a.startKidsAgeScan() {
		t.Fatal("background start ignored the scheduled pause")
	}
	a.ageRatings.mu.RLock()
	running := a.ageRatings.running
	kept := a.ageRatings.nextRunAt
	a.ageRatings.mu.RUnlock()
	if running {
		t.Fatal("age scan started during the pause")
	}
	if kept.Before(next.Add(-time.Second)) || kept.After(next.Add(time.Second)) {
		t.Fatalf("next run = %v, want %v", kept, next)
	}
}

func TestAgeScanBackgroundStartChecksNewTitlesDuringPause(t *testing.T) {
	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Response": "True", "Rated": "G"})
	}))
	defer omdbSrv.Close()

	a := testAgeScanApp(t, omdbSrv.URL, 2)
	a.cfg.PortalDisabled = true
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 99, Source: "none", Status: ageStatusUnknown, CheckedAt: time.Now()})
	a.scheduleKidsResume(time.Now().Add(time.Hour))

	if !a.startKidsAgeScan() {
		t.Fatal("new unchecked title should start the scan")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		a.ageRatings.mu.RLock()
		running := a.ageRatings.running
		a.ageRatings.mu.RUnlock()
		if !running {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	entry, ok := a.ageRatings.get("movie:2")
	if !ok || entry.Status != ageStatusOK || entry.Age != 0 {
		t.Fatalf("movie:2 = %+v ok=%v, want OMDb rating", entry, ok)
	}
}

func TestAgeScanManualStartIgnoresScheduledPause(t *testing.T) {
	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Response": "True", "Rated": "PG"})
	}))
	defer omdbSrv.Close()

	a := testAgeScanApp(t, omdbSrv.URL, 1)
	a.cfg.PortalDisabled = true
	a.scheduleKidsResume(time.Now().Add(time.Hour))
	if !a.startKidsAgeScanNow() {
		t.Fatal("manual start should run during a scheduled pause")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := a.ageRatings.get("movie:1"); ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("manual scan did not store a rating")
}

func TestKinopoiskFallsBackToNextKeyOnLimit(t *testing.T) {
	var keys []string
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-API-KEY")
		keys = append(keys, key)
		if key == "kp-one" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Path != "/api/v2.2/films/482" {
			t.Errorf("kinopoisk path = %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"ratingAgeLimits": "age12"})
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.setKinopoiskKeys([]string{"kp-one", "kp-two"})
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Херши", Year: "2026", Genre: "Семейный", KinopoiskID: "482"}},
	}}}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 6, Source: "tmdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})

	a.runKidsAgeScan(context.Background())

	entry, ok := a.ageRatings.get("movie:1")
	if !ok || !ageIsRussian(entry) || entry.Age != 12 || entry.Source != "kinopoisk" {
		t.Fatalf("entry = %+v ok=%v, want Russian age 12 from the second key", entry, ok)
	}
	if len(keys) != 2 || keys[0] != "kp-one" || keys[1] != "kp-two" {
		t.Fatalf("keys used = %v", keys)
	}
	a.ageRatings.mu.RLock()
	paused := time.Now().Before(a.ageRatings.kpPaused)
	firstPaused := time.Now().Before(a.ageRatings.kpPausedKeys["kp-one"])
	a.ageRatings.mu.RUnlock()
	if paused {
		t.Fatal("Kinopoisk should keep working while another key is available")
	}
	if !firstPaused {
		t.Fatal("the exhausted key should be paused")
	}
}

func TestKinopoiskPausesWhenAllKeysReachLimit(t *testing.T) {
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.setKinopoiskKeys([]string{"kp-one", "kp-two"})
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Херши", Year: "2026", Genre: "Семейный", KinopoiskID: "482"}},
	}}}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 6, Source: "tmdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})

	a.runKidsAgeScan(context.Background())

	a.ageRatings.mu.RLock()
	paused := time.Now().Before(a.ageRatings.kpPaused)
	a.ageRatings.mu.RUnlock()
	if !paused {
		t.Fatal("Kinopoisk should pause after every key reaches the daily limit")
	}
}

func TestKinopoiskUsesFreshKeyWhileAnotherIsPaused(t *testing.T) {
	var used string
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used = r.Header.Get("X-API-KEY")
		_ = json.NewEncoder(w).Encode(map[string]string{"ratingAgeLimits": "age6"})
	}))
	defer kpSrv.Close()

	a := testApp()
	a.cfg.PortalDisabled = true
	a.cfg.setKinopoiskKeys([]string{"kp-old", "kp-new"})
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.ageRatings.mu.Lock()
	a.ageRatings.kpPaused = time.Now().Add(12 * time.Hour)
	a.ageRatings.kpPausedKeys = map[string]time.Time{"kp-old": a.ageRatings.kpPaused}
	a.ageRatings.mu.Unlock()
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies: []movie{{ID: "1", Name: "Херши", Year: "2026", Genre: "Семейный", KinopoiskID: "482"}},
	}}}

	a.runKidsAgeScan(context.Background())

	if used != "kp-new" {
		t.Fatalf("used key = %q, want kp-new", used)
	}
	entry, ok := a.ageRatings.get("movie:1")
	if !ok || entry.Age != 6 || entry.Source != "kinopoisk" {
		t.Fatalf("entry = %+v ok=%v", entry, ok)
	}
}
