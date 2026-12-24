package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUspehXtream(t *testing.T) {
	const token = "test-subscription"
	var denied atomic.Bool
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("API authorization forwarded to CDN")
		}
		switch r.URL.Path {
		case "/live/main.m3u8":
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"/key?test-subscription\"\n#EXTINF:5,\npart.ts?test-subscription\n")
		case "/live/part.ts", "/key":
			if r.URL.RawQuery != token {
				t.Error("missing segment query")
			}
			fmt.Fprint(w, "fixture")
		case "/file.mp4":
			if r.Header.Get("Range") != "bytes=2-5" {
				t.Error("expected range")
			}
			w.Header().Set("Content-Range", "bytes 2-5/8")
			w.WriteHeader(http.StatusPartialContent)
			fmt.Fprint(w, "2345")
		case "/ep/2":
			fmt.Fprint(w, "second episode")
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.Header.Get("Authorization") != "Bearer "+token || q.Get("raw") != "1" {
			t.Error("invalid API request")
		}
		switch r.URL.Path {
		case "/api/channels":
			if denied.Load() {
				fmt.Fprint(w, `{"channels":[{"id":"error_subscription_expired","name":"test-subscription"}]}`)
				return
			}
			fmt.Fprintf(w, `{"channels":[{"id":101,"name":"One","group":"News","stream_url":"%s/live/main.m3u8","logo":"/logo?test-subscription"},{"id":"101","name":"duplicate","stream_url":"/dup"}]}`, cdn.URL)
		case "/api/vod":
			if q.Get("type") == "series" {
				fmt.Fprintf(w, `{"items":[{"id":"202","title":"TV","episodes_count":"2","episode_tmpl":"%s/ep/{episode}"}]}`, cdn.URL)
				return
			}
			fmt.Fprintf(w, `{"total_pages":2,"items":[{"id":10%s,"title":"Movie","year":2025,"rating":8.4,"duration_min":90,"stream_url":"%s/file.mp4?test-subscription"}]}`, q.Get("page"), cdn.URL)
		default:
			http.NotFound(w, r)
		}
	}))
	defer api.Close()
	a := testApp()
	u := &uspehClient{token: token, origin: api.URL, api: api.Client(), media: cdn.Client(), ctx: context.Background()}
	a.uspeh = u
	u.refresh(true)
	if u.lastErr != "" {
		t.Fatal(u.lastErr)
	}
	if len(a.xtreamLiveCategories()) != 1 || len(a.xtreamCategories(true)) != 2 || len(a.xtreamCategories(false)) != 2 {
		t.Fatal("expected both portals")
	}
	req := httptest.NewRequest("GET", "/", nil)
	live := a.xtreamLiveStreams(req, "")
	movies := a.xtreamMovies(uspehID("category", "movie"))
	shows := a.xtreamSeries(uspehID("category", "series"))
	if len(live) != 1 || live[0]["stream_icon"] != "" || len(movies) != 2 || len(shows) != 1 || len(a.xtreamMovies("")) != 3 {
		t.Fatal("wrong group filtering, deduplication or pagination")
	}
	movieID := fmt.Sprint(movies[0]["stream_id"])
	showID := fmt.Sprint(shows[0]["series_id"])
	info := a.xtreamVODInfo(movieID)
	if info["info"].(map[string]any)["duration_secs"] != 5400 || movieID == "101" || showID == "202" {
		t.Fatal("missing metadata or ID collision")
	}
	output, _ := json.Marshal([]any{movies, shows, live, info, a.vodStatusView()})
	if strings.Contains(string(output), token) || strings.Contains(string(output), cdn.URL) {
		t.Fatal("upstream URL leaked")
	}
	a.lib = newLibrary()
	a.lib.ApplyPlaylist(sampleItems())
	a.epgIndex = sampleIndex()
	original := a.playlistStreams(req, "")
	combined := a.xtreamLiveStreams(req, "")
	if len(original) == 0 || len(combined) != len(original)+1 || !reflect.DeepEqual(combined[:len(original)], original) {
		t.Fatal("portal changed existing live streams or their numbering")
	}
	a.lib = nil
	portal := a.cat
	a.cat = nil
	if len(a.xtreamMovies("")) != 2 || len(a.xtreamSeries("")) != 1 {
		t.Fatal("Uspeh should work without VPortal")
	}
	mux := http.NewServeMux()
	a.routes(mux)
	get := func(path, byteRange string, status int) string {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		if byteRange != "" {
			r.Header.Set("Range", byteRange)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), token) {
			t.Fatalf("unexpected response: %d", w.Code)
		}
		return w.Body.String()
	}
	body := get("/player_api.php?username=portal&password=secret&action=get_series_info&series_id="+showID, "", 200)
	var details struct {
		Episodes map[string][]episode `json:"episodes"`
	}
	if json.Unmarshal([]byte(body), &details) != nil || len(details.Episodes["1"]) != 2 {
		t.Fatal("missing episodes")
	}
	episodeID := details.Episodes["1"][1].ID
	if n, err := strconv.ParseInt(episodeID, 10, 64); err != nil || n >= 1<<53 {
		t.Fatal("episode ID cannot roundtrip through player")
	}
	if get("/series/portal/secret/"+episodeID+".m3u8", "", 200) != "second episode" {
		t.Fatal("episode template")
	}
	if get("/movie/portal/secret/"+movieID+".m3u8", "bytes=2-5", 206) != "2345" {
		t.Fatal("movie seeking")
	}
	playlist := get(fmt.Sprintf("/live/portal/secret/%v.m3u8", live[0]["stream_id"]), "", 200)
	key := hlsURI.FindStringSubmatch(playlist)
	if len(key) != 2 || get(key[1], "", 200) != "fixture" {
		t.Fatal("HLS URI")
	}
	segment := strings.Split(playlist, "\n")[3]
	if get(segment, "", 200) != "fixture" {
		t.Fatal("HLS segment")
	}
	get(strings.Replace(segment, "/secret/", "/invalid/", 1), "", 401)
	a.cat = portal
	denied.Store(true)
	u.refresh(false)
	if len(a.xtreamLiveStreams(req, "")) != 0 || len(a.xtreamMovies("")) != 1 || u.lastErr != errUspehAccess.Error() {
		t.Fatal("access denial should clear only the affected portal")
	}
	get(segment, "", 404)
}

func TestUspehSettings(t *testing.T) {
	a := testApp()
	a.cfg.DataDir = t.TempDir()
	save := func(payload string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		a.handleSettingsAPI(w, httptest.NewRequest("POST", "/api/settings", strings.NewReader(payload)))
		if w.Code != want || strings.Contains(w.Body.String(), "test-subscription") {
			t.Fatal("bad response or secret exposed")
		}
	}
	if a.settingsView()["uspehUrl"] != "" {
		t.Fatal("portal must be empty before configuration")
	}
	save(`{"uspehToken":"test-subscription"}`, 400)
	save(`{"uspehUrl":"https://first.example"}`, 200)
	save(`{"uspehToken":"test-subscription"}`, 200)
	save(`{"uspehUrl":"https://mag.example"}`, 400)
	if a.settingsView()["uspehUrl"] != "https://first.example" {
		t.Fatal("saved token must not follow a change of portal")
	}
	save(`{"uspehUrl":"https://MAG.example:443/","uspehToken":"test-subscription"}`, 200)
	save(`{"uspehUrl":"https://mag.example/"}`, 200)
	save(`{"uspehToken":""}`, 200)
	save(`{"uspehToken":"invalid value"}`, 400)
	b := testApp()
	b.cfg.DataDir = a.cfg.DataDir
	b.loadLocalSettings()
	if b.cfg.UspehToken != "test-subscription" || b.settingsView()["uspehSet"] != true {
		t.Fatal("token did not survive restart")
	}
	if b.settingsView()["uspehUrl"] != "https://mag.example" {
		t.Fatal("portal URL did not survive restart")
	}
	save(`{"clearUspeh":true}`, 200)
	raw, err := os.ReadFile(a.settingsPath())
	if err != nil || strings.Contains(string(raw), "test-subscription") || a.cfg.UspehToken != "" {
		t.Fatal("token not cleared")
	}
}

func TestNormalizeUspehURL(t *testing.T) {
	for _, raw := range []string{
		"", "   ", "http://mag.example", "https://", "https://user@mag.example",
		"https://mag.example/path", "https://mag.example?token=value",
		"https://mag.example/#fragment", "https://mag.example:99999",
	} {
		if _, err := normalizeUspehURL(raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	if origin, err := normalizeUspehURL(" https://MAG.example:8443/ "); err != nil || origin != "https://mag.example:8443" {
		t.Fatal("unexpected origin", origin, err)
	}
}

func TestUspehMediaBlocksPrivateHosts(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected local request")
		_, _ = io.WriteString(w, "unreachable")
	}))
	defer s.Close()
	if resp, err := newUspehMediaClient().Get(s.URL); err == nil {
		resp.Body.Close()
		t.Fatal("reached private host")
	}
}
