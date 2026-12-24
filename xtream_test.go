package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testApp() *app {
	cat := newCatalog()
	cat.VODCategories = []category{{ID: "10", Name: "фильмы"}}
	cat.SeriesCategories = []category{{ID: "20", Name: "сериалы"}}
	cat.Movies = []movie{{ID: "101", FID: "101", Name: "Film", CategoryID: "10", Icon: "http://img/1.jpg"}}
	cat.Series = []series{{ID: "202", FID: "202", Name: "Show", CategoryID: "20", Cover: "http://img/2.jpg", Year: "2024"}}
	cat.SeriesInfo = map[string]seriesDetails{
		"202": {
			Info: cat.Series[0],
			Episodes: []episode{{
				ID: "303", FID: "303", SeriesID: "202", Season: 1, EpisodeNum: 1, Title: "Серия 1",
			}},
		},
	}
	cat.index()
	return &app{
		cfg: config{XtreamUsername: "portal", XtreamPassword: "secret", PublicURL: "http://192.168.1.10:8080"},
		cat: cat,
		vod: catalogStatus{Ready: true, Movies: 1, Series: 1, Categories: 2},
	}
}

func TestPlayerAPILoginAndCatalog(t *testing.T) {
	a := testApp()
	a.lib = newLibrary()
	a.lib.ApplyPlaylist(sampleItems())
	a.epgIndex = sampleIndex()
	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var login map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &login); err != nil {
		t.Fatal(err)
	}
	user := login["user_info"].(map[string]any)
	if user["auth"].(float64) != 1 {
		t.Fatalf("auth = %#v", user["auth"])
	}

	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_live_categories", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var liveCats []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &liveCats); err != nil || len(liveCats) != 2 {
		t.Fatalf("live categories = %s", rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_live_streams", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var liveStreams []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &liveStreams); err != nil || len(liveStreams) != 3 {
		t.Fatalf("live = %s", rec.Body.String())
	}
	if liveStreams[0]["tv_archive"] != float64(1) || liveStreams[0]["tv_archive_duration"] != float64(7) {
		t.Fatalf("archive fields = %#v", liveStreams[0])
	}

	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_vod_streams", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var movies []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &movies); err != nil {
		t.Fatal(err)
	}
	if len(movies) != 1 || movies[0]["container_extension"] != "m3u8" {
		t.Fatalf("movies = %#v", movies)
	}
	if movies[0]["added"] != "0000000101" {
		t.Fatalf("movie added = %#v", movies[0]["added"])
	}

	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var shows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &shows); err != nil {
		t.Fatal(err)
	}
	if len(shows) != 1 || shows[0]["last_modified"] != "0000000202" || shows[0]["releaseDate"] != "2024" {
		t.Fatalf("series = %#v", shows)
	}

	req = httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series_info&series_id=202", nil)
	rec = httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	episodes := info["episodes"].(map[string]any)
	if len(episodes["1"].([]any)) != 1 {
		t.Fatalf("episodes = %#v", episodes)
	}
	ep := episodes["1"].([]any)[0].(map[string]any)
	epInfo := ep["info"].(map[string]any)
	if epInfo["movie_image"] != "" {
		t.Fatalf("episode preview = %#v", epInfo["movie_image"])
	}
	if ep["added"] != "0000000202" {
		t.Fatalf("episode added = %#v", ep["added"])
	}
	infoBlock := info["info"].(map[string]any)
	if infoBlock["last_modified"] != "0000000202" {
		t.Fatalf("series last_modified = %#v", infoBlock["last_modified"])
	}
}

func TestPlayerAPIRejectsBadPassword(t *testing.T) {
	a := testApp()
	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=wrong", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	if !strings.Contains(rec.Body.String(), `"auth":0`) {
		t.Fatalf("body = %s", rec.Body.String())
	}
}

func TestParsePlaybackPath(t *testing.T) {
	kind, user, pass, id, ok := parsePlaybackPath("/movie/portal/secret/101.m3u8")
	if !ok || kind != "movie" || user != "portal" || pass != "secret" || id != "101" {
		t.Fatalf("parsed %v %s %s %s %s", ok, kind, user, pass, id)
	}
}

func TestPlaybackRedirect(t *testing.T) {
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type": "stream",
			"url":  "http://cdn.example/film.m3u8",
			"variants": map[string]string{
				"auto": "http://cdn.example/auto.m3u8",
			},
		})
	}))
	defer portal.Close()

	a := testApp()
	a.cfg.PortalLink = "portal::[key:abc]" + portal.URL
	a.client = portal.Client()

	req := httptest.NewRequest(http.MethodGet, "/movie/portal/secret/101.m3u8", nil)
	rec := httptest.NewRecorder()
	a.handlePlayback(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Location") != "http://cdn.example/auto.m3u8" {
		t.Fatalf("location = %q", rec.Header().Get("Location"))
	}
}
