package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOMDbAndKinopoiskArtworkFallback(t *testing.T) {
	omdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") != "imdb-secret" {
			t.Fatalf("missing omdb key")
		}
		if r.URL.Query().Get("Episode") == "1" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": "True",
				"Poster":   "https://img.example/ep1.jpg",
				"Plot":     "Первая серия",
			})
			return
		}
		if r.URL.Query().Get("Episode") == "2" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": "True",
				"Poster":   "N/A",
				"Plot":     "Вторая серия",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Response": "True",
			"imdbID":   "tt123",
			"Type":     "series",
			"Poster":   "https://img.example/omdb-cover.jpg",
		})
	}))
	defer omdb.Close()

	kp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "kp-secret" {
			t.Fatalf("missing kinopoisk key")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"films": []map[string]any{{
				"filmId":           77,
				"nameRu":           "Династия",
				"type":             "TV_SERIES",
				"year":             2017,
				"posterUrlPreview": "https://img.example/kp.jpg",
			}},
		})
	}))
	defer kp.Close()

	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.IMDbAPIKey = "imdb-secret"
	a.cfg.OMDbBaseURL = omdb.URL
	a.cfg.KinopoiskAPIKey = "kp-secret"
	a.cfg.KinopoiskBaseURL = kp.URL
	a.client = omdb.Client()
	a.cat.Series[0].Name = "Династия. Сезон 6."
	a.cat.Series[0].Year = "2025"
	a.cat.Series[0].Cover = "http://img/2.jpg"
	a.cat.SeriesInfo["202"] = seriesDetails{
		Info: a.cat.Series[0],
		Episodes: []episode{
			{ID: "303", FID: "303", SeriesID: "202", Season: 1, EpisodeNum: 1, Title: "Серия 1", Icon: "http://img/2.jpg"},
			{ID: "304", FID: "304", SeriesID: "202", Season: 1, EpisodeNum: 2, Title: "Серия 2", Icon: "http://img/2.jpg"},
		},
	}
	a.cat.index()
	a.loadOMDbCache()
	a.loadKinopoiskCache()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series_info&series_id=202", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	eps := info["episodes"].(map[string]any)["6"].([]any)
	first := eps[0].(map[string]any)["info"].(map[string]any)["movie_image"]
	second := eps[1].(map[string]any)["info"].(map[string]any)["movie_image"]
	if first != "https://img.example/ep1.jpg" {
		t.Fatalf("episode 1 preview = %#v", first)
	}
	if second != "" {
		t.Fatalf("episode 2 preview = %#v", second)
	}
	if eps[0].(map[string]any)["info"].(map[string]any)["plot"] != "Первая серия" {
		t.Fatalf("episode 1 plot = %#v", eps[0].(map[string]any)["info"].(map[string]any)["plot"])
	}
	if eps[1].(map[string]any)["info"].(map[string]any)["plot"] != "Вторая серия" {
		t.Fatalf("episode 2 plot = %#v", eps[1].(map[string]any)["info"].(map[string]any)["plot"])
	}
	if info["info"].(map[string]any)["cover"] != "https://img.example/kp.jpg" {
		t.Fatalf("series cover = %#v", info["info"].(map[string]any)["cover"])
	}
}

func TestPickKinopoiskFilmPrefersLongSeriesForLaterSeason(t *testing.T) {
	films := []kinopoiskFilm{
		{FilmID: 588761, NameRU: "Династия", NameEN: "Dynasty", Type: "TV_SERIES", Year: "2017", PosterURLPreview: "https://img.example/dynasty.jpg"},
		{FilmID: 4923594, NameRU: "Династия", NameEN: "The Dynasty", Type: "MINI_SERIES", Year: "2024", PosterURLPreview: "https://img.example/mini.jpg"},
	}
	film, poster := pickKinopoiskFilm(films, "Династия", 2025, 6)
	if film.FilmID != 588761 || poster != "https://img.example/dynasty.jpg" {
		t.Fatalf("film = %#v poster = %q", film, poster)
	}
	ranked := rankKinopoiskFilms([]kinopoiskFilm{
		{FilmID: 588761, NameRU: "Династия", NameEN: "Dynasty", Type: "TV_SERIES", Year: "2017", PosterURLPreview: "https://img.example/dynasty.jpg"},
		{FilmID: 161278, NameRU: "Династия", NameEN: "Dynasty", Type: "TV_SERIES", Year: "1981", PosterURLPreview: "https://img.example/dynasty1981.jpg"},
	}, "Династия", 2025, 6)
	if len(ranked) != 2 {
		t.Fatalf("ranked = %#v", ranked)
	}
}

func TestOMDbUsesKinopoiskOriginalTitle(t *testing.T) {
	omdb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		title := r.URL.Query().Get("t")
		if r.URL.Query().Get("Episode") == "1" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": "True",
				"Poster":   "https://img.example/silo-ep1.jpg",
				"Plot":     "Описание серии",
			})
			return
		}
		if title == "Silo" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"Response": "True",
				"imdbID":   "tt14688458",
				"Type":     "series",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"Response": "False",
			"Error":    "Series not found!",
		})
	}))
	defer omdb.Close()

	kp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/search-by-keyword"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"films": []map[string]any{{
					"filmId":           4541515,
					"nameRu":           "Укрытие",
					"nameEn":           "Silo",
					"type":             "TV_SERIES",
					"year":             "2023",
					"posterUrlPreview": "https://img.example/kp-silo.jpg",
				}},
			})
		case strings.HasSuffix(r.URL.Path, "/seasons"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"number": 1,
					"episodes": []map[string]any{{
						"seasonNumber":  1,
						"episodeNumber": 1,
						"nameEn":        "Freedom Day",
					}},
				}},
			})
		case r.URL.Path == "/api/v1/staff":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"nameRu":        "Ребекка Фергюсон",
				"professionKey": "ACTOR",
			}})
		case strings.HasSuffix(r.URL.Path, "/videos"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"url":  "https://www.youtube.com/watch?v=silo",
					"name": "Trailer",
					"site": "YOUTUBE",
				}},
			})
		case strings.Contains(r.URL.Path, "/images"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]any{{
					"imageUrl": "https://img.example/silo-still.jpg",
				}},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"kinopoiskId":     4541515,
				"nameOriginal":    "Silo",
				"ratingKinopoisk": 7.7,
				"genres":          []map[string]any{{"genre": "фантастика"}},
			})
		}
	}))
	defer kp.Close()

	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.IMDbAPIKey = "imdb-secret"
	a.cfg.OMDbBaseURL = omdb.URL
	a.cfg.KinopoiskAPIKey = "kp-secret"
	a.cfg.KinopoiskBaseURL = kp.URL
	a.client = omdb.Client()
	a.cat.Series[0].Name = "Укрытие. Сезон 1."
	a.cat.Series[0].Year = "2023"
	a.cat.Series[0].Cover = "http://portal/posters/h/1.jpg"
	a.cat.SeriesInfo["202"] = seriesDetails{
		Info: a.cat.Series[0],
		Episodes: []episode{
			{ID: "303", FID: "303", SeriesID: "202", Season: 1, EpisodeNum: 1, Title: "Серия 1", Icon: "http://portal/posters/h/1.jpg"},
		},
	}
	a.cat.index()
	a.loadOMDbCache()
	a.loadKinopoiskCache()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series_info&series_id=202", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	seriesInfo := info["info"].(map[string]any)
	if seriesInfo["cast"] != "Ребекка Фергюсон" {
		t.Fatalf("cast = %#v", seriesInfo["cast"])
	}
	if seriesInfo["youtube_trailer"] != "https://www.youtube.com/watch?v=silo" {
		t.Fatalf("trailer = %#v", seriesInfo["youtube_trailer"])
	}
	ep := info["episodes"].(map[string]any)["1"].([]any)[0].(map[string]any)
	if ep["title"] != "Freedom Day" {
		t.Fatalf("title = %#v", ep["title"])
	}
	if ep["info"].(map[string]any)["movie_image"] != "https://img.example/silo-ep1.jpg" {
		t.Fatalf("preview = %#v", ep["info"].(map[string]any)["movie_image"])
	}
	if ep["info"].(map[string]any)["plot"] != "Описание серии" {
		t.Fatalf("plot = %#v", ep["info"].(map[string]any)["plot"])
	}
}
