package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsKidsCandidate(t *testing.T) {
	cases := []struct {
		genre string
		want  bool
	}{
		{"Мультфильм, Приключения", true},
		{"Семейный, Комедия", true},
		{"Мультфильм, Ужасы", false},
		{"Мультфильм, Аниме", false},
		{"Боевик, Триллер", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isKidsCandidate(tc.genre); got != tc.want {
			t.Errorf("isKidsCandidate(%q) = %v, want %v", tc.genre, got, tc.want)
		}
	}
}

func TestAgeRatingParsing(t *testing.T) {
	if age, ok := parseKinopoiskAgeLimit("age12"); !ok || age != 12 {
		t.Fatalf("parseKinopoiskAgeLimit(age12) = %d, %v", age, ok)
	}
	if age, ok := parseKinopoiskAgeLimit("age0"); !ok || age != 0 {
		t.Fatalf("parseKinopoiskAgeLimit(age0) = %d, %v", age, ok)
	}
	if age, ok := parseMPAAAge("PG-13"); !ok || age != 12 {
		t.Fatalf("parseMPAAAge(PG-13) = %d, %v", age, ok)
	}
	if age, ok := parseMPAAAge("R"); !ok || age != 18 {
		t.Fatalf("parseMPAAAge(R) = %d, %v", age, ok)
	}
	if age, ok := parseMPAAAge("TV-Y"); !ok || age != 0 {
		t.Fatalf("parseMPAAAge(TV-Y) = %d, %v", age, ok)
	}
}

func TestKidsXtreamIsolationAndAgeFilter(t *testing.T) {
	a := testApp()
	a.cfg.KidsEnabled = true
	a.cfg.KidsUsername = "kids"
	a.cfg.KidsPassword = "secret"
	a.cfg.KidsMaxAge = 12
	a.ageRatings = newAgeRatingStore(t.TempDir())

	a.lib = newLibrary()
	a.lib.ApplyPlaylist([]playlistEntry{
		{Name: "Карусель", URL: "https://provider.example/iptv/t/1/index.m3u8", Group: "детские", Duration: "0", TvgRec: "3"},
		{Name: "Первый", URL: "https://provider.example/iptv/t/2/index.m3u8", Group: "новости", Duration: "0", TvgRec: "7"},
	})

	a.kino = &kinoClient{
		data: kinoData{
			vod: &kinoVOD{
				movies: []movie{
					{ID: "1", Name: "Мультик 6+", Genre: "Мультфильм", Year: "2020"},
					{ID: "2", Name: "Фильм 16+", Genre: "Семейный", Year: "2021"},
					{ID: "3", Name: "Непроверенный", Genre: "Мультфильм", Year: "2022"},
					{ID: "4", Name: "Боевик", Genre: "Боевик", Year: "2023"},
				},
				series: []series{
					{ID: "10", Name: "Мультсериал 0+", Genre: "Мультфильм", Year: "2020"},
					{ID: "11", Name: "Взрослый мульт", Genre: "Мультфильм, Криминал", Year: "2020"},
				},
			},
		},
	}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 6, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("movie:2", ageRatingEntry{Age: 16, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("series:10", ageRatingEntry{Age: 0, Source: "omdb", Status: ageStatusOK, CheckedAt: time.Now()})

	// Live categories for kids should contain only "детские".
	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=kids&password=secret&action=get_live_categories", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var liveCats []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &liveCats); err != nil || len(liveCats) != 1 || liveCats[0]["category_name"] != "детские" {
		t.Fatalf("kids live categories = %s", rec.Body.String())
	}

	// Movies for kids (maxAge 12) should include only movie 1 (age 6).
	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=kids&password=secret&action=get_vod_streams", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var movies []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &movies); err != nil || len(movies) != 1 || movies[0]["name"] != "Мультик 6+" {
		t.Fatalf("kids movies = %s", rec.Body.String())
	}

	// Series for kids should include only series 10.
	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=kids&password=secret&action=get_series", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var shows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &shows); err != nil || len(shows) != 1 || shows[0]["name"] != "Мультсериал 0+" {
		t.Fatalf("kids series = %s", rec.Body.String())
	}

	if a.kidsChannelCount() != 1 || len(a.kidsMovies("")) != 1 || len(a.kidsSeries("")) != 1 {
		t.Fatalf("kids output counts movies=%d series=%d channels=%d", len(a.kidsMovies("")), len(a.kidsSeries("")), a.kidsChannelCount())
	}
	view := a.vodStatusView()
	if view["kidsEnabled"] != true || view["kidsMovies"] != 1 || view["kidsSeries"] != 1 || view["kidsChannels"] != 1 {
		t.Fatalf("kids status counts = %#v", map[string]any{
			"kidsEnabled":  view["kidsEnabled"],
			"kidsMovies":   view["kidsMovies"],
			"kidsSeries":   view["kidsSeries"],
			"kidsChannels": view["kidsChannels"],
		})
	}
	if view["kidsUsername"] != "kids" {
		t.Fatalf("kids username = %v", view["kidsUsername"])
	}

	a.cfg.KidsForeignRatings = []string{"PG"}
	if got := a.kidsSeries(""); len(got) != 0 {
		t.Fatalf("G rating stayed after only PG was selected: %+v", got)
	}
	if got := a.kidsMovies(""); len(got) != 1 || got[0]["name"] != "Мультик 6+" {
		t.Fatalf("russian rating dropped from kids movies: %+v", got)
	}
	a.ageRatings.set("series:10", ageRatingEntry{Age: 6, Source: "omdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})
	if got := a.kidsSeries(""); len(got) != 1 || got[0]["name"] != "Мультсериал 0+" {
		t.Fatalf("selected PG rating was not allowed: %+v", got)
	}
}

func TestKidsHideAnimeRemovesMoviesAndSeries(t *testing.T) {
	a := testApp()
	a.cfg.KidsEnabled = true
	a.cfg.KidsUsername = "kids"
	a.cfg.KidsPassword = "secret"
	a.cfg.KidsMaxAge = 12
	a.cfg.HideAnimeKids = true
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{
		data: kinoData{
			vod: &kinoVOD{
				movies: []movie{
					{ID: "1", Name: "Мультик", Genre: "Мультфильм", Year: "2020"},
					{ID: "2", Name: "Anime Movie", Genre: "Мультфильм", Year: "2021"},
				},
				series: []series{
					{ID: "10", Name: "Мультсериал", Genre: "Мультфильм", Year: "2020"},
					{ID: "11", Name: "Аниме сериал", Genre: "Мультфильм", Year: "2021"},
					{ID: "12", Name: "Пощади меня, великий господин! / Da wang rao ming", Genre: "Боевик, Фэнтези, Приключения, Мультфильм", Country: "Китай", Year: "2021"},
					{ID: "13", Name: "Западный мультсериал", Genre: "Мультфильм", Country: "США", Year: "2020"},
				},
				byID: map[string]movie{
					"1": {ID: "1", Name: "Мультик", Genre: "Мультфильм"},
					"2": {ID: "2", Name: "Anime Movie", Genre: "Мультфильм"},
				},
				shows: map[string]series{
					"10": {ID: "10", Name: "Мультсериал", Genre: "Мультфильм"},
					"11": {ID: "11", Name: "Аниме сериал", Genre: "Мультфильм"},
					"12": {ID: "12", Name: "Пощади меня, великий господин! / Da wang rao ming", Genre: "Боевик, Фэнтези, Приключения, Мультфильм", Country: "Китай"},
					"13": {ID: "13", Name: "Западный мультсериал", Genre: "Мультфильм", Country: "США"},
				},
			},
		},
	}
	a.ageRatings.set("movie:1", ageRatingEntry{Age: 6, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("movie:2", ageRatingEntry{Age: 6, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("series:10", ageRatingEntry{Age: 0, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("series:11", ageRatingEntry{Age: 0, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("series:12", ageRatingEntry{Age: 6, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
	a.ageRatings.set("series:13", ageRatingEntry{Age: 0, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})

	if got := a.kidsMovies(""); len(got) != 1 || got[0]["name"] != "Мультик" {
		t.Fatalf("kids movies = %+v", got)
	}
	if got := a.kidsSeries(""); len(got) != 2 || got[0]["name"] != "Мультсериал" || got[1]["name"] != "Западный мультсериал" {
		t.Fatalf("kids series = %+v", got)
	}
	if a.kidsMovieCount() != 1 || a.kidsSeriesCount() != 2 {
		t.Fatalf("kids counts movies=%d series=%d", a.kidsMovieCount(), a.kidsSeriesCount())
	}

	reqInfo := httptest.NewRequest(http.MethodGet, "/player_api.php?username=kids&password=secret&action=get_series_info&series_id=12", nil)
	recInfo := httptest.NewRecorder()
	a.handlePlayerAPI(recInfo, reqInfo)
	if !strings.Contains(recInfo.Body.String(), `"info":{}`) || strings.Contains(recInfo.Body.String(), "Пощади") {
		t.Fatalf("kids donghua series info = %s", recInfo.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=kids&password=secret&action=get_vod_info&vod_id=2", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	if rec.Body.String() != "{}\n" && rec.Body.String() != "{}" {
		t.Fatalf("kids anime vod info = %s", rec.Body.String())
	}

	a.cfg.HideAnime = true
	a.cfg.HideAnimeKids = false
	if got := a.kidsMovies(""); len(got) != 2 {
		t.Fatalf("adult hide flag changed kids movies: %+v", got)
	}
}

func TestAgeScanRateLimitFallback(t *testing.T) {
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	defer kpSrv.Close()

	omdbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"Response": "True", "Rated": "PG"})
	}))
	defer omdbSrv.Close()

	a := testApp()
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL
	a.cfg.IMDbAPIKey = "omdb-key"
	a.cfg.OMDbBaseURL = omdbSrv.URL
	a.ageRatings = newAgeRatingStore(t.TempDir())
	a.kino = &kinoClient{
		data: kinoData{
			vod: &kinoVOD{
				movies: []movie{{ID: "1", Name: "Toy Story", Year: "1995", Genre: "Мультфильм", KinopoiskID: "482", IMDbID: "tt0114709"}},
			},
		},
	}
	a.runKidsAgeScan(context.Background())
	entry, ok := a.ageRatings.get("movie:1")
	if !ok || entry.Status != ageStatusOK || entry.Age != 6 || entry.Source != "omdb" {
		t.Fatalf("unexpected entry after fallback: %+v ok=%v", entry, ok)
	}
}
