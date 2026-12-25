package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestKinoXtream(t *testing.T) {
	const token = "kino-access"
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("API authorization forwarded to CDN")
		}
		switch r.URL.Path {
		case "/live/main.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:5,\npart.ts\n")
		case "/live/part.ts":
			fmt.Fprint(w, "live-segment")
		case "/movie.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:5,\nmovie.ts\n")
		case "/movie.ts":
			fmt.Fprint(w, "movie-bytes")
		case "/ep2.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:5,\nep2.ts\n")
		case "/ep2.ts":
			fmt.Fprint(w, "episode-two")
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Errorf("missing bearer on %s", r.URL.Path)
		}
		switch {
		case r.URL.Path == "/v1/tv":
			fmt.Fprintf(w, `{"channels":[{"id":7,"title":"Матч","stream":"%s/live/main.m3u8","logos":{"s":"http://img/live.png"}}]}`, cdn.URL)
		case r.URL.Path == "/v1/items" && r.URL.Query().Get("type") == "movie":
			fmt.Fprint(w, `{"items":[{"id":10,"title":"Фильм","year":2020,"plot":"Описание","kinopoisk_rating":8.1,"duration":{"total":90},"genres":[{"title":"Драма"}],"posters":{"big":"http://img/1.jpg"}}],"pagination":{"total":1,"current":1,"perpage":20}}`)
		case r.URL.Path == "/v1/items" && r.URL.Query().Get("type") == "serial":
			fmt.Fprint(w, `{"items":[{"id":20,"title":"Сериал","year":2021,"genres":[{"title":"Комедия"}],"posters":{"medium":"http://img/2.jpg"}}],"pagination":{"total":1,"current":1,"perpage":20}}`)
		case r.URL.Path == "/v1/items":
			fmt.Fprint(w, `{"items":[],"pagination":{"total":0,"current":1,"perpage":20}}`)
		case r.URL.Path == "/v1/items/10":
			fmt.Fprintf(w, `{"item":{"id":10,"videos":[{"files":[{"h":720,"url":{"hls":"%s/movie.m3u8"}}]}]}}`, cdn.URL)
		case r.URL.Path == "/v1/items/20":
			fmt.Fprintf(w, `{"item":{"id":20,"seasons":[{"number":1,"episodes":[{"title":"Первая","files":[{"h":720,"url":{"hls":"%s/ep1.m3u8"}}]},{"title":"Вторая","files":[{"h":1080,"url":{"hls":"%s/ep2.m3u8"}}]}]}]}}`, cdn.URL, cdn.URL)
		case r.URL.Path == "/v1/device/notify":
			fmt.Fprint(w, `{"status":200}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	a := testApp()
	k := &kinoClient{
		origin: api.URL, clientID: "id", clientSecret: "secret", access: token,
		api: api.Client(), media: cdn.Client(), ctx: context.Background(),
	}
	a.kino = k
	k.refreshCatalog(true)
	if k.lastErr != "" {
		t.Fatal(k.lastErr)
	}
	req := httptest.NewRequest("GET", "/", nil)
	live := a.xtreamLiveStreams(req, "")
	movies := a.xtreamMovies(kinoID("category", "movie"))
	shows := a.xtreamSeries(kinoID("category", "serial"))
	cats := a.xtreamCategories(true)
	if len(cats) != 4 {
		t.Fatalf("movie categories = %d, want 4", len(cats))
	}
	if cats[1]["category_name"] != "Новинки" || cats[2]["category_name"] != "Популярное" || cats[3]["category_name"] != kinoName {
		t.Fatalf("unexpected movie categories: %v", cats)
	}
	if len(a.xtreamLiveCategories()) != 0 || len(live) != 0 || len(movies) != 1 || len(shows) != 1 {
		t.Fatalf("catalog sizes liveCats=%d live=%d movies=%d series=%d", len(a.xtreamLiveCategories()), len(live), len(movies), len(shows))
	}
	movieID := fmt.Sprint(movies[0]["stream_id"])
	showID := fmt.Sprint(shows[0]["series_id"])
	if movieID == "10" || showID == "20" {
		t.Fatal("native ids leaked into Xtream")
	}
	output, _ := json.Marshal([]any{movies, shows, live, a.vodStatusView()})
	if strings.Contains(string(output), token) || strings.Contains(string(output), cdn.URL) {
		t.Fatal("upstream URL or token leaked")
	}

	mux := http.NewServeMux()
	a.routes(mux)
	get := func(path string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status || strings.Contains(w.Body.String(), token) {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := get("/player_api.php?username=portal&password=secret&action=get_series_info&series_id="+showID, 200)
	var details struct {
		Episodes map[string][]episode `json:"episodes"`
	}
	if json.Unmarshal([]byte(body), &details) != nil || len(details.Episodes["1"]) != 2 {
		t.Fatal("missing episodes")
	}
	episodeID := details.Episodes["1"][1].ID
	playlist := get("/series/portal/secret/"+episodeID+".m3u8", 200)
	segment := strings.Split(strings.TrimSpace(playlist), "\n")[2]
	if get(segment, 200) != "episode-two" {
		t.Fatal("episode playback")
	}
	moviePlaylist := get("/movie/portal/secret/"+movieID+".m3u8", 200)
	movieSeg := strings.Split(strings.TrimSpace(moviePlaylist), "\n")[2]
	if get(movieSeg, 200) != "movie-bytes" {
		t.Fatal("movie playback")
	}
}

func TestKinoSettingsHideSecrets(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	save := func(payload string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		a.handleSettingsAPI(w, httptest.NewRequest("POST", "/api/settings", strings.NewReader(payload)))
		if w.Code != want || strings.Contains(w.Body.String(), "kino-secret") || strings.Contains(w.Body.String(), "kino-access") {
			t.Fatalf("bad response: %d %s", w.Code, w.Body.String())
		}
	}
	save(`{"kinopubClientId":"kino-id","kinopubClientSecret":"kino-secret"}`, 400)
	save(`{"kinopubUrl":"https://api.example","kinopubClientId":"kino-id","kinopubClientSecret":"kino-secret"}`, 200)
	if a.settingsView()["kinopubUrl"] != "https://api.example" || a.settingsView()["kinopubClientSet"] != true || a.settingsView()["kinopubSet"] != false {
		t.Fatal("client credentials should be stored without treating the source as connected")
	}
	a.cfgMu.Lock()
	a.cfg.KinoAccess = "kino-access"
	a.cfgMu.Unlock()
	if err := a.saveLocalSettings(a.currentConfig()); err != nil {
		t.Fatal(err)
	}
	b := testApp()
	b.cfg.DataDir = a.cfg.DataDir
	b.loadLocalSettings()
	if b.cfg.KinoURL != "https://api.example" || b.cfg.KinoClientSecret != "kino-secret" || b.cfg.KinoAccess != "kino-access" {
		t.Fatal("credentials did not survive restart")
	}
	save(`{"clearKinopub":true}`, 200)
	raw, err := os.ReadFile(a.settingsPath())
	if err != nil || strings.Contains(string(raw), "kino-secret") || strings.Contains(string(raw), "kino-access") {
		t.Fatal("secrets not cleared")
	}
}

func TestKinoDeviceFlow(t *testing.T) {
	var polls int
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("grant_type") {
		case "device_code":
			fmt.Fprint(w, `{"code":"dev-code","user_code":"ABCDEF","verification_uri":"https://device.example/confirm","expires_in":600,"interval":5}`)
		case "device_token":
			polls++
			if polls == 1 {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":"authorization_pending"}`)
				return
			}
			fmt.Fprint(w, `{"access_token":"kino-access","refresh_token":"kino-refresh","expires_in":3600}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	device, err := startKinoDevice(context.Background(), api.Client(), api.URL, "id", "secret")
	if err != nil || device.UserCode != "ABCDEF" {
		t.Fatalf("device = %#v err=%v", device, err)
	}
	k := &kinoClient{origin: api.URL, clientID: "id", clientSecret: "secret", api: api.Client(), ctx: context.Background(), device: device}
	if err := k.pollDevice(); err != errKinoPending {
		t.Fatalf("first poll = %v", err)
	}
	if err := k.pollDevice(); err != nil || k.token() != "kino-access" {
		t.Fatalf("second poll token=%q err=%v", k.token(), err)
	}
}

func TestNormalizeKinoURL(t *testing.T) {
	if origin, err := normalizeKinoURL(""); err != nil || origin != "" {
		t.Fatalf("empty origin = %q err=%v", origin, err)
	}
	for _, raw := range []string{
		"http://api.example", "https://", "https://user@api.example",
		"https://api.example/path", "https://api.example?token=value",
		"https://api.example/#fragment", "https://api.example:99999",
	} {
		if _, err := normalizeKinoURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if origin, err := normalizeKinoURL(" https://API.example:8443/ "); err != nil || origin != "https://api.example:8443" {
		t.Fatal("unexpected origin", origin, err)
	}
}

func TestKinoIDsDoNotCollide(t *testing.T) {
	movie := atoiDefault(kinoID("movie", "10"))
	live := atoiDefault(kinoID("live", "7"))
	series := atoiDefault(kinoID("series", "20"))
	episode := atoiDefault(kinoEpisodeID(kinoID("series", "20"), 1, 2))
	if movie < 1<<49 || live < 1<<50 || series < 1<<36 || episode >= 1<<53 {
		t.Fatalf("id ranges movie=%d live=%d series=%d episode=%d", movie, live, series, episode)
	}
	if isUspehPlayback("movie", kinoID("movie", "10")) || isKinoPlayback("movie", uspehID("movie", "10")) {
		t.Fatal("KinoPub and Uspeh playback ranges overlap")
	}
}

func TestKinoPaginationUsesPageCount(t *testing.T) {
	// Mirrors the live API: total is the page count (2), total_items is records (3), perpage 2.
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/items" || r.URL.Query().Get("type") != "movie" {
			fmt.Fprint(w, `{"items":[],"pagination":{"total":0,"current":1,"perpage":2,"total_items":0}}`)
			return
		}
		switch r.URL.Query().Get("page") {
		case "1":
			fmt.Fprint(w, `{"items":[{"id":1,"title":"A"},{"id":2,"title":"B"}],"pagination":{"total":2,"current":1,"perpage":2,"total_items":3}}`)
		case "2":
			fmt.Fprint(w, `{"items":[{"id":3,"title":"C"}],"pagination":{"total":2,"current":2,"perpage":2,"total_items":3}}`)
		default:
			t.Errorf("requested extra page %s", r.URL.Query().Get("page"))
			fmt.Fprint(w, `{"items":[]}`)
		}
	}))
	defer api.Close()
	k := &kinoClient{origin: api.URL, access: "x", api: api.Client(), ctx: context.Background()}
	v := &kinoVOD{byID: map[string]movie{}, native: map[string]string{}, shows: map[string]series{}, showIDs: map[string]string{}}
	if err := k.loadType(v, "movie", true); err != nil {
		t.Fatal(err)
	}
	if len(v.movies) != 3 || len(v.movieCats) != 3 {
		t.Fatalf("movies=%d categories=%d, want 3 and 3", len(v.movies), len(v.movieCats))
	}
}

func TestKinoRetriesTransientErrors(t *testing.T) {
	calls := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "bad gateway", http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, `{"items":[{"id":1,"title":"A"}],"pagination":{"total":1,"current":1,"perpage":50,"total_items":1}}`)
	}))
	defer api.Close()
	k := &kinoClient{origin: api.URL, access: "x", api: api.Client(), ctx: context.Background()}
	var page kinoPage
	if err := k.get("/v1/items?type=movie&page=1", &page); err != nil {
		t.Fatalf("get after transient 502: %v", err)
	}
	if calls != 2 || len(page.Items) != 1 {
		t.Fatalf("calls=%d items=%d, want 2 and 1", calls, len(page.Items))
	}
}

func TestKinoCacheAndFreshSync(t *testing.T) {
	freshPhase := false
	freshRequests := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := r.URL.Query().Get("type")
		page := r.URL.Query().Get("page")
		sort := r.URL.Query().Get("sort")
		if !freshPhase {
			if kind == "movie" && page == "1" {
				fmt.Fprint(w, `{"items":[{"id":1,"title":"Old Movie"}],"pagination":{"total":1,"current":1,"perpage":50,"total_items":1}}`)
				return
			}
			if kind == "serial" && page == "1" {
				fmt.Fprint(w, `{"items":[{"id":2,"title":"Old Show"}],"pagination":{"total":1,"current":1,"perpage":50,"total_items":1}}`)
				return
			}
			fmt.Fprint(w, `{"items":[],"pagination":{"total":1,"current":1,"perpage":50,"total_items":0}}`)
			return
		}
		if sort != "-updated" {
			t.Errorf("expected sort=-updated in fresh sync, got %q", sort)
		}
		freshRequests++
		if kind == "movie" && page == "1" {
			fmt.Fprint(w, `{"items":[{"id":10,"title":"New Movie"},{"id":1,"title":"Old Movie"}],"pagination":{"total":5,"current":1,"perpage":50,"total_items":250}}`)
			return
		}
		if kind == "movie" && page == "2" {
			fmt.Fprint(w, `{"items":[{"id":1,"title":"Old Movie"}],"pagination":{"total":5,"current":2,"perpage":50,"total_items":250}}`)
			return
		}
		if kind == "serial" {
			fmt.Fprint(w, `{"items":[{"id":2,"title":"Old Show"}],"pagination":{"total":5,"current":1,"perpage":50,"total_items":250}}`)
			return
		}
		fmt.Fprint(w, `{"items":[],"pagination":{"total":1,"current":1,"perpage":50,"total_items":0}}`)
	}))
	defer api.Close()

	cacheFile := filepath.Join(t.TempDir(), "kinopub.json")
	k := &kinoClient{origin: api.URL, access: "x", api: api.Client(), ctx: context.Background(), cachePath: cacheFile}
	if _, err := k.videos(); err != nil {
		t.Fatalf("initial backfill: %v", err)
	}

	// Simulate restart: new client loads cache from disk and runs incremental fresh sync.
	freshPhase = true
	k2 := &kinoClient{origin: api.URL, access: "x", api: api.Client(), ctx: context.Background(), cachePath: cacheFile}
	k2.loadCache()
	if len(k2.data.vod.movies) != 1 || len(k2.data.vod.series) != 1 {
		t.Fatalf("loaded cache: movies=%d series=%d, want 1 and 1", len(k2.data.vod.movies), len(k2.data.vod.series))
	}
	v, err := k2.videos()
	if err != nil {
		t.Fatalf("fresh sync: %v", err)
	}
	if len(v.movies) != 2 || len(v.series) != 1 {
		t.Fatalf("after fresh sync: movies=%d series=%d, want 2 and 1", len(v.movies), len(v.series))
	}
	if freshRequests != 5 {
		t.Fatalf("freshRequests=%d, want 5 (2 movie + 1 documovie + 1 serial + 1 docuserial)", freshRequests)
	}
}

func TestKinoTopLists(t *testing.T) {
	hits := 0
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		kind := r.URL.Query().Get("type")
		switch {
		case r.URL.Path == "/v1/items" && kind == "movie":
			fmt.Fprint(w, `{"items":[{"id":1,"title":"Old","year":2010,"kinopoisk_rating":5.0},{"id":2,"title":"New","year":2025,"kinopoisk_rating":6.0},{"id":3,"title":"Hit","year":2015,"kinopoisk_rating":9.0}],"pagination":{"total":1,"current":1,"perpage":50,"total_items":3}}`)
		case r.URL.Path == "/v1/items" && kind == "serial":
			fmt.Fprint(w, `{"items":[{"id":4,"title":"Show","year":2024}],"pagination":{"total":1,"current":1,"perpage":50,"total_items":1}}`)
		case r.URL.Path == "/v1/items/fresh" && kind == "movie":
			fmt.Fprint(w, `{"items":[{"id":2,"title":"New","year":2025,"kinopoisk_rating":6.0}],"pagination":{}}`)
		case r.URL.Path == "/v1/items/popular" && kind == "movie":
			fmt.Fprint(w, `{"items":[{"id":3,"title":"Hit","year":2015,"kinopoisk_rating":9.0}],"pagination":{}}`)
		case r.URL.Path == "/v1/items/fresh" && kind == "serial", r.URL.Path == "/v1/items/popular" && kind == "serial":
			fmt.Fprint(w, `{"items":[{"id":4,"title":"Show","year":2024}],"pagination":{}}`)
		default:
			fmt.Fprint(w, `{"items":[],"pagination":{}}`)
		}
	}))
	defer api.Close()

	k := &kinoClient{origin: api.URL, access: "x", api: api.Client(), ctx: context.Background()}
	v, err := k.videos()
	if err != nil {
		t.Fatal(err)
	}
	k.mu.Lock()
	k.data.vod = v
	k.mu.Unlock()
	if err := k.refreshTop(true); err != nil {
		t.Fatal(err)
	}
	before := hits
	if err := k.refreshTop(false); err != nil {
		t.Fatal(err)
	}
	if hits != before {
		t.Fatalf("refreshTop(false) hit the API within 12h: %d extra requests", hits-before)
	}
	vod := k.data.vod
	if len(vod.movies) != 3 {
		t.Fatalf("main movies=%d, want 3", len(vod.movies))
	}
	if len(vod.freshMovies) != 1 || vod.freshMovies[0].Name != "New" || vod.freshMovies[0].CategoryID != kinoID("category", "movie:fresh") {
		t.Fatalf("fresh movies = %+v", vod.freshMovies)
	}
	if len(vod.popMovies) != 1 || vod.popMovies[0].Name != "Hit" || vod.popMovies[0].CategoryID != kinoID("category", "movie:popular") {
		t.Fatalf("popular movies = %+v", vod.popMovies)
	}
	if len(vod.freshSeries) != 1 || len(vod.popSeries) != 1 {
		t.Fatalf("series fresh=%d popular=%d, want 1 and 1", len(vod.freshSeries), len(vod.popSeries))
	}
	if len(vod.movieCats) != 3 {
		t.Fatalf("movie categories=%d, want 3", len(vod.movieCats))
	}

	a := testApp()
	a.cat = nil
	a.kino = k
	allMovies := a.xtreamMovies("")
	if len(allMovies) != 3 {
		t.Fatalf("deduped movies=%d, want 3", len(allMovies))
	}
	seenIDs := map[int]bool{}
	catCounts := map[string]int{}
	for _, m := range allMovies {
		id := m["stream_id"].(int)
		if seenIDs[id] {
			t.Fatalf("duplicate stream_id %d in get_vod_streams", id)
		}
		seenIDs[id] = true
		catCounts[m["category_id"].(string)]++
	}
	if catCounts[kinoID("category", "movie:fresh")] != 1 || catCounts[kinoID("category", "movie:popular")] != 1 || catCounts[kinoID("category", "movie")] != 1 {
		t.Fatalf("unexpected category distribution: %v", catCounts)
	}
	if len(a.xtreamSeries("")) != 1 {
		t.Fatalf("deduped series=%d, want 1", len(a.xtreamSeries("")))
	}
}

func TestKinoBackupRefreshesTopLists(t *testing.T) {
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		kind := r.URL.Query().Get("type")
		switch {
		case r.URL.Path == "/v1/items/fresh" && kind == "movie":
			fmt.Fprint(w, `{"items":[{"id":20,"title":"Fresh Film","year":2026}],"pagination":{}}`)
		case r.URL.Path == "/v1/items/popular" && kind == "movie":
			fmt.Fprint(w, `{"items":[{"id":30,"title":"Popular Film","year":2025}],"pagination":{}}`)
		case r.URL.Path == "/v1/items/fresh" && kind == "serial":
			fmt.Fprint(w, `{"items":[{"id":40,"title":"Fresh Show","year":2026}],"pagination":{}}`)
		case r.URL.Path == "/v1/items/popular" && kind == "serial":
			fmt.Fprint(w, `{"items":[{"id":50,"title":"Popular Show","year":2025}],"pagination":{}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()

	dir := t.TempDir()
	a := testApp()
	a.cfg.DataDir = dir
	a.kino = &kinoClient{
		origin: api.URL, access: "x", api: api.Client(),
		ctx: context.Background(), cachePath: filepath.Join(dir, "kinopub.json"),
	}

	backupPayload, err := json.Marshal(kinoCache{
		Movies: []movie{{ID: kinoID("movie", "10"), FID: "10", Name: "Archive Film", Year: "2020"}},
		Series: []series{{ID: kinoID("series", "11"), FID: "11", Name: "Archive Show", Year: "2020"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	a.handleKinoBackup(rec, httptest.NewRequest(http.MethodPost, "/api/kinopub/backup", strings.NewReader(string(backupPayload))))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var resp struct {
		OK         bool   `json:"ok"`
		Movies     int    `json:"movies"`
		Series     int    `json:"series"`
		TopUpdated bool   `json:"topUpdated"`
		TopError   string `json:"topError"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.OK || !resp.TopUpdated || resp.TopError != "" || resp.Movies != 3 || resp.Series != 3 {
		t.Fatalf("unexpected backup response: %+v", resp)
	}
	vod := a.kino.snapshot().vod
	if len(vod.freshMovies) != 1 || vod.freshMovies[0].Name != "Fresh Film" {
		t.Fatalf("fresh movies = %+v", vod.freshMovies)
	}
	if len(vod.popMovies) != 1 || vod.popMovies[0].Name != "Popular Film" {
		t.Fatalf("popular movies = %+v", vod.popMovies)
	}
	if len(vod.freshSeries) != 1 || vod.freshSeries[0].Name != "Fresh Show" {
		t.Fatalf("fresh series = %+v", vod.freshSeries)
	}
	if len(vod.popSeries) != 1 || vod.popSeries[0].Name != "Popular Show" {
		t.Fatalf("popular series = %+v", vod.popSeries)
	}
}

func TestKinoPrefersHLS4MultiAudio(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/hls4/master.m3u8":
			fmt.Fprint(w, "#EXTM3U\n"+
				"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"Русский (Дубляж)\",LANGUAGE=\"ru\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio-ru.m3u8\"\n"+
				"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"English\",LANGUAGE=\"en\",DEFAULT=NO,AUTOSELECT=YES,URI=\"audio-en.m3u8\"\n"+
				"#EXT-X-STREAM-INF:BANDWIDTH=5000000,RESOLUTION=1920x1080,AUDIO=\"aud\"\n"+
				"video.m3u8\n")
		case "/hls4/audio-en.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-MAP:URI=\"init.m4a\"\n#EXTINF:4,\nseg1.m4s\n")
		case "/hls4/init.m4a":
			fmt.Fprint(w, "en-init")
		case "/hls4/seg1.m4s":
			fmt.Fprint(w, "en-audio")
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/items/10" {
			fmt.Fprintf(w, `{"item":{"id":10,"videos":[{"files":[{"h":1080,"url":{"hls":"%s/hls/single.m3u8","hls2":"%s/hls2/single.m3u8","hls4":"%s/hls4/master.m3u8"}}]}]}}`, cdn.URL, cdn.URL, cdn.URL)
			return
		}
		http.NotFound(w, r)
	}))
	defer api.Close()

	a := testApp()
	v := newKinoVOD()
	movieID := kinoID("movie", "10")
	v.movies = []movie{{ID: movieID, FID: "10", Name: "MultiAudio"}}
	v.byID[movieID], v.native[movieID] = v.movies[0], "10"
	a.kino = &kinoClient{
		origin: api.URL, access: "tok", api: api.Client(), media: cdn.Client(),
		ctx: context.Background(), data: kinoData{vod: v},
	}

	mux := http.NewServeMux()
	a.routes(mux)
	get := func(path string) string {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status=%d body=%s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	master := get("/movie/portal/secret/" + movieID + ".m3u8")
	if !strings.Contains(master, `NAME="Русский (Дубляж)"`) || !strings.Contains(master, `NAME="English"`) {
		t.Fatalf("missing audio tracks in master playlist:\n%s", master)
	}
	if strings.Contains(master, cdn.URL) {
		t.Fatalf("upstream URL leaked:\n%s", master)
	}
	matches := hlsURI.FindAllStringSubmatch(master, -1)
	if len(matches) != 2 {
		t.Fatalf("expected 2 rewritten audio URIs, got %d:\n%s", len(matches), master)
	}
	enPlaylist := get(matches[1][1])
	enInit := hlsURI.FindStringSubmatch(enPlaylist)
	if len(enInit) != 2 || get(enInit[1]) != "en-init" {
		t.Fatalf("failed to proxy fMP4 init segment: %s", enPlaylist)
	}
	lines := strings.Split(strings.TrimSpace(enPlaylist), "\n")
	if get(lines[len(lines)-1]) != "en-audio" {
		t.Fatalf("failed to proxy English audio segment")
	}
}

func TestKinoCacheSchedulesCatalogRefresh(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kinopub.json")
	vodAt := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	raw, err := json.Marshal(kinoCache{
		Movies: []movie{{ID: "m1", FID: "10", Name: "Фильм"}},
		VODAt:  vodAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	k := &kinoClient{cachePath: path, catalogEvery: 6 * time.Hour, freshEvery: 3 * time.Hour}
	k.loadCache()
	if !k.lastFull.Equal(vodAt) || !k.nextFull.Equal(vodAt.Add(6*time.Hour)) || !k.nextVOD.Equal(vodAt.Add(3*time.Hour)) {
		t.Fatalf("schedule full=%s next=%s fresh=%s", k.lastFull, k.nextFull, k.nextVOD)
	}
}

func TestKinoChannelsRefreshWithCatalog(t *testing.T) {
	var tvHits atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/tv":
			tvHits.Add(1)
			fmt.Fprint(w, `{"channels":[{"id":7,"title":"Матч","stream":"http://cdn.example/live.m3u8"}]}`)
		case r.URL.Path == "/v1/items":
			fmt.Fprint(w, `{"items":[],"pagination":{"total":0,"current":1,"perpage":20}}`)
		case strings.HasPrefix(r.URL.Path, "/v1/items/"):
			fmt.Fprint(w, `{"items":[],"pagination":{"total":0,"current":1,"perpage":20}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	k := &kinoClient{
		origin: api.URL, access: "kino-access", api: api.Client(), ctx: context.Background(),
		catalogEvery: 6 * time.Hour, freshEvery: 3 * time.Hour,
		data: kinoData{vod: &kinoVOD{movies: []movie{{ID: "m1", FID: "10", Name: "Фильм"}}}},
		nextFull: time.Now().Add(time.Hour),
		lastFull: time.Now().Add(-time.Hour),
	}
	k.refreshCatalog(false)
	if k.lastErr != "" {
		t.Fatal(k.lastErr)
	}
	if tvHits.Load() != 1 || len(k.snapshot().channels) != 1 {
		t.Fatalf("first refresh tv=%d channels=%d", tvHits.Load(), len(k.snapshot().channels))
	}
	k.refreshCatalog(false)
	if tvHits.Load() != 1 {
		t.Fatalf("channels refreshed again before catalog: %d", tvHits.Load())
	}
	k.nextFull = time.Now().Add(-time.Minute)
	k.refreshCatalog(false)
	if tvHits.Load() != 2 {
		t.Fatalf("catalog refresh did not reload channels: %d", tvHits.Load())
	}
	_, _, _, status := k.status()
	if status["updatedAt"] == "" || status["nextAt"] == "" {
		t.Fatalf("status times = %#v", status)
	}
}
