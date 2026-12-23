package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSplitSeriesTitle(t *testing.T) {
	title, season := splitSeriesTitle("Династия. Сезон 6.")
	if title != "Династия" || season != 6 {
		t.Fatalf("got %q %d", title, season)
	}
	title, season = splitSeriesTitle("Show Season 2")
	if title != "Show" || season != 2 {
		t.Fatalf("got %q %d", title, season)
	}
	title, season = splitSeriesTitle("Укрытие")
	if title != "Укрытие" || season != 0 {
		t.Fatalf("got %q %d", title, season)
	}
	title, season = splitSeriesTitle("Питт. Сезон 1. [HDR]")
	if title != "Питт" || season != 1 {
		t.Fatalf("got %q %d", title, season)
	}
}

func TestTMDBStillsAppliedToSeriesInfo(t *testing.T) {
	tmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "tmdb-secret" {
			t.Fatalf("missing api key")
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/search/tv"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{
					"id":             11,
					"name":           "Династия",
					"original_name":  "Dynasty",
					"first_air_date": "2017-10-11",
					"popularity":     40,
				}},
			})
		case r.URL.Path == "/tv/11/season/6":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"episodes": []map[string]any{{
					"episode_number": 1,
					"still_path":     "/still1.jpg",
					"name":           "Пилот",
					"overview":       "Описание первой серии",
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer tmdb.Close()

	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.TMDBAPIKey = "tmdb-secret"
	a.cfg.TMDBBaseURL = tmdb.URL
	a.cfg.TMDBImageBase = "https://image.example/w300"
	a.client = tmdb.Client()
	a.cat.Series[0].Name = "Династия. Сезон 6."
	a.cat.Series[0].Year = "2025"
	a.cat.SeriesInfo["202"] = seriesDetails{
		Info: a.cat.Series[0],
		Episodes: []episode{{
			ID: "303", FID: "303", SeriesID: "202", Season: 1, EpisodeNum: 1, Title: "Серия 1", Icon: "http://img/2.jpg",
		}},
	}
	a.cat.index()
	a.loadTMDBCache()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series_info&series_id=202", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	ep := info["episodes"].(map[string]any)["6"].([]any)[0].(map[string]any)
	got := ep["info"].(map[string]any)["movie_image"]
	if got != "https://image.example/w300/still1.jpg" {
		t.Fatalf("preview = %#v", got)
	}
	if ep["info"].(map[string]any)["plot"] != "Описание первой серии" {
		t.Fatalf("plot = %#v", ep["info"].(map[string]any)["plot"])
	}
	if ep["title"] != "Пилот" {
		t.Fatalf("title = %#v", ep["title"])
	}
}

func TestTMDBMissKeepsSeriesPoster(t *testing.T) {
	tmdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
	}))
	defer tmdb.Close()

	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.TMDBAPIKey = "tmdb-secret"
	a.cfg.TMDBBaseURL = tmdb.URL
	a.client = tmdb.Client()
	a.loadTMDBCache()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series_info&series_id=202", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	ep := info["episodes"].(map[string]any)["1"].([]any)[0].(map[string]any)
	got := ep["info"].(map[string]any)["movie_image"]
	if got != "" {
		t.Fatalf("preview = %#v", got)
	}
	backdrop := info["info"].(map[string]any)["backdrop_path"].([]any)
	if len(backdrop) != 0 {
		t.Fatalf("backdrop = %#v", backdrop)
	}
}
