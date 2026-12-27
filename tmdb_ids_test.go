package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func tmdbTestApp(t *testing.T, handler http.HandlerFunc) *app {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	a := testApp()
	a.cfg.DataDir = dir
	a.cfg.TMDBAPIKey = "tmdb-key"
	a.cfg.TMDBBaseURL = srv.URL
	a.tmdbIDs = newTMDBIDStore(dir)
	a.tmdbIDs.pace = 0
	a.ageRatings = newAgeRatingStore(dir)
	a.client = srv.Client()
	return a
}

func TestTMDBFindRequiresSingleNamespace(t *testing.T) {
	a := tmdbTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/find/tt0000001":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"movie_results": []map[string]any{{"id": 11}},
				"tv_results":    []any{},
			})
		case "/find/tt0000002":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"movie_results": []map[string]any{{"id": 11}, {"id": 12}},
			})
		case "/movie/11/release_dates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"iso_3166_1": "RU", "release_dates": []map[string]any{{"certification": "12+"}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	id, status, err := a.findTMDBByIMDb(context.Background(), "tt0000001", false)
	if err != nil || status != tmdbMatchOK || id != 11 {
		t.Fatalf("single find = %d %s %v", id, status, err)
	}
	id, status, err = a.findTMDBByIMDb(context.Background(), "tt0000002", false)
	if err != nil || status != tmdbMatchUnsure || id != 0 {
		t.Fatalf("ambiguous find = %d %s %v", id, status, err)
	}
}

func TestTMDBTitleSearchRequiresExactMatchAndConfirm(t *testing.T) {
	var details atomic.Int32
	a := tmdbTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search/movie":
			query := r.URL.Query().Get("query")
			if query == "Точное имя" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{{
						"id": 21, "title": "Точное имя", "original_title": "Exact Name", "release_date": "2001-02-03",
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{
					"id": 99, "title": "Другое имя", "original_title": "Other", "release_date": "2001-01-01",
				}},
			})
		case "/movie/21":
			details.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": 21, "title": "Точное имя", "original_title": "Exact Name", "release_date": "2001-02-03",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	id, status, err := a.searchTMDBTitle(context.Background(), tmdbCandidate{Name: "Точное имя", Year: "2001"})
	if err != nil || status != tmdbMatchOK || id != 21 || details.Load() != 1 {
		t.Fatalf("exact search = %d %s details=%d err=%v", id, status, details.Load(), err)
	}
	id, status, err = a.searchTMDBTitle(context.Background(), tmdbCandidate{Name: "Первый результат", Year: "2001"})
	if err != nil || status != tmdbMatchNone || id != 0 {
		t.Fatalf("loose search = %d %s %v", id, status, err)
	}
}

func TestTMDBMatchIgnoresKinopoiskID(t *testing.T) {
	var kpHits atomic.Int32
	kpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kpHits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(kpSrv.Close)

	a := tmdbTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	a.cfg.KinopoiskAPIKey = "kp-key"
	a.cfg.KinopoiskBaseURL = kpSrv.URL

	cand := tmdbCandidate{Key: "movie:55", Name: "Фильм", Year: "1999", KinopoiskID: "55"}
	if err := a.resolveTMDBCandidate(context.Background(), cand); err != nil {
		t.Fatal(err)
	}
	if kpHits.Load() != 0 {
		t.Fatalf("kinopoisk calls = %d, want 0", kpHits.Load())
	}
	if _, ok := a.tmdbIDs.matchedID("movie:55"); ok {
		t.Fatal("kinopoisk id alone must not create a tmdb id")
	}
}

func TestTMDBCacheSkipsSecondLookup(t *testing.T) {
	var finds atomic.Int32
	a := tmdbTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/find/tt0000007":
			finds.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"movie_results": []map[string]any{{"id": 7}}})
		case "/movie/7/release_dates":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"iso_3166_1": "US", "release_dates": []map[string]any{{"certification": "PG"}}},
				},
			})
		case "/search/movie", "/search/tv":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	a.cat.Movies[0].ID = "101"
	a.cat.Movies[0].Name = "Кэш"
	a.cat.Movies[0].Year = "2000"
	a.cat.Movies[0].IMDbID = "tt0000007"
	a.cat.index()

	a.runTMDBMatch(context.Background())
	if finds.Load() != 1 {
		t.Fatalf("finds = %d, want 1", finds.Load())
	}
	if id := a.tmdbIDFor(false, "101"); id != "7" {
		t.Fatalf("stored id = %q", id)
	}
	age, ok := a.ageRatings.get("movie:101")
	if !ok || age.Age != 6 || age.Source != "tmdb" {
		t.Fatalf("age = %+v ok=%v", age, ok)
	}

	reloaded := newTMDBIDStore(a.cfg.DataDir)
	a.tmdbIDs = reloaded
	a.runTMDBMatch(context.Background())
	if finds.Load() != 1 {
		t.Fatalf("second pass finds = %d, want 1", finds.Load())
	}

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_vod_streams", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var movies []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &movies); err != nil {
		t.Fatal(err)
	}
	if len(movies) != 1 || movies[0]["tmdb"] != "7" || movies[0]["tmdb_id"] != "7" {
		t.Fatalf("movies = %#v", movies)
	}
	if finds.Load() != 1 {
		t.Fatalf("xtream lookup called tmdb %d times", finds.Load())
	}
}

func TestTMDBNotFoundDoesNotStopMatch(t *testing.T) {
	a := tmdbTestApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/find/tt0000008":
			w.WriteHeader(http.StatusNotFound)
		case "/find/tt0000009":
			_ = json.NewEncoder(w).Encode(map[string]any{"movie_results": []map[string]any{{"id": 9}}})
		case "/movie/9/release_dates":
			w.WriteHeader(http.StatusNotFound)
		case "/search/movie", "/search/tv":
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []any{}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	a.cat.Movies = []movie{
		{ID: "108", Name: "Нет карточки", Year: "2001", IMDbID: "tt0000008"},
		{ID: "109", Name: "Без возраста", Year: "2002", IMDbID: "tt0000009"},
	}
	a.cat.Series = nil
	a.cat.index()

	a.runTMDBMatch(context.Background())
	if a.tmdbIDs.view()["lastError"] != "" {
		t.Fatalf("lastError = %v", a.tmdbIDs.view()["lastError"])
	}
	if _, ok := a.tmdbIDs.matchedID("movie:108"); ok {
		t.Fatal("missing tmdb card must stay unmatched")
	}
	if id := a.tmdbIDFor(false, "109"); id != "9" {
		t.Fatalf("stored id = %q", id)
	}
}

func TestAnimeCountryHidesCartoonWithoutAnimeWord(t *testing.T) {
	if !animeSeriesVOD(series{Name: "Пощади меня, великий господин!", Genre: "Мультфильм", Country: "Китай"}, "") {
		t.Fatal("chinese cartoon was not treated as anime")
	}
	if animeSeriesVOD(series{Name: "Мультсериал", Genre: "Мультфильм", Country: "США"}, "") {
		t.Fatal("western cartoon was treated as anime")
	}
	if animeSeriesVOD(series{Name: "Дорама", Genre: "Драма", Country: "Япония"}, "") {
		t.Fatal("japanese live action was treated as anime")
	}
}

func TestKinoFillAnimeMeta(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/items" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("type") == "serial" {
			_, _ = w.Write([]byte(`{"items":[{"id":20,"title":"Пощади меня, великий господин!","genres":[{"title":"Мультфильм"}],"countries":[{"title":"Китай"}],"subtype":""}],"pagination":{"total":1,"current":1,"perpage":20,"total_items":1}}`))
			return
		}
		_, _ = w.Write([]byte(`{"items":[],"pagination":{"total":1,"current":1,"perpage":20,"total_items":0}}`))
	}))
	defer api.Close()

	id := kinoID("series", "20")
	k := &kinoClient{
		origin: api.URL, access: "x", api: api.Client(), ctx: context.Background(),
		cachePath: filepath.Join(t.TempDir(), "kinopub.json"),
		data: kinoData{vod: &kinoVOD{
			series:  []series{{ID: id, FID: "20", Name: "Пощади меня, великий господин!", Genre: "Мультфильм"}},
			shows:   map[string]series{id: {ID: id, FID: "20", Name: "Пощади меня, великий господин!", Genre: "Мультфильм"}},
			showIDs: map[string]string{id: "20"},
			byID:    map[string]movie{}, native: map[string]string{},
		}},
		progress: map[string]kinoState{"serial": {Done: true}},
	}
	if err := k.fillAnimeMeta(); err != nil {
		t.Fatal(err)
	}
	got := k.snapshot().vod.shows[id]
	if got.Country != "Китай" || !animeSeriesVOD(got, "") {
		t.Fatalf("series meta = %+v", got)
	}
	if !k.animeMeta {
		t.Fatal("anime meta pass was not marked done")
	}
}

func TestKinoFillExternalIDs(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/items" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("type") == "movie" {
			fmtBody := `{"items":[{"id":10,"title":"Фильм","year":2020,"imdb":114709,"kinopoisk":482}],"pagination":{"total":1,"current":1,"perpage":20,"total_items":1}}`
			_, _ = w.Write([]byte(fmtBody))
			return
		}
		_, _ = w.Write([]byte(`{"items":[],"pagination":{"total":1,"current":1,"perpage":20,"total_items":0}}`))
	}))
	defer api.Close()

	id := kinoID("movie", "10")
	k := &kinoClient{
		origin: api.URL, access: "x", api: api.Client(), ctx: context.Background(),
		cachePath: filepath.Join(t.TempDir(), "kinopub.json"),
		data: kinoData{vod: &kinoVOD{
			movies: []movie{{ID: id, FID: "10", Name: "Фильм", Year: "2020"}},
			byID:   map[string]movie{id: {ID: id, FID: "10", Name: "Фильм", Year: "2020"}},
			native: map[string]string{id: "10"},
			shows:  map[string]series{}, showIDs: map[string]string{},
		}},
		progress: map[string]kinoState{"movie": {Done: true}},
	}
	if err := k.fillExternalIDs(); err != nil {
		t.Fatal(err)
	}
	got := k.snapshot().vod.byID[id]
	if got.IMDbID != "tt0114709" || got.KinopoiskID != "482" {
		t.Fatalf("ids = %+v", got)
	}
	if !k.externalIDs {
		t.Fatal("external id pass was not marked done")
	}
}
