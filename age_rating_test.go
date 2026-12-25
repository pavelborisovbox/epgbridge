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
