package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestTimeshiftRedirectsToProviderArchive(t *testing.T) {
	a := testApp()
	a.lib = newLibrary()
	a.lib.ApplyPlaylist(sampleItems())
	a.epgIndex = sampleIndex()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_live_streams", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var streams []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &streams); err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(int64(streams[0]["stream_id"].(float64)), 10)
	live := streams[0]["direct_source"].(string)

	start := time.Now().Add(-time.Hour).In(moscowLocation).Format("2006-01-02:15-04")
	path := fmt.Sprintf("/timeshift/portal/secret/60/%s/%s.ts", start, id)
	rec = httptest.NewRecorder()
	a.handleTimeshift(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("timeshift status = %d body=%s", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, live+"?utc=") || !strings.Contains(loc, "&lutc=") {
		t.Fatalf("archive location = %s", loc)
	}
	utc, _ := strconv.ParseInt(strings.TrimPrefix(strings.Split(strings.Split(loc, "utc=")[1], "&")[0], ""), 10, 64)
	if want := time.Now().Add(-time.Hour).Unix(); utc < want-120 || utc > want+120 {
		t.Fatalf("utc = %d, want about %d", utc, want)
	}
}

func TestTimeshiftRejectsBadRequests(t *testing.T) {
	a := testApp()
	a.lib = newLibrary()
	a.lib.ApplyPlaylist(sampleItems())
	a.epgIndex = sampleIndex()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_live_streams", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var streams []map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &streams)
	id := strconv.FormatInt(int64(streams[0]["stream_id"].(float64)), 10)
	now := time.Now().In(moscowLocation)

	cases := map[string]struct {
		path string
		code int
	}{
		"wrong password": {fmt.Sprintf("/timeshift/portal/wrong/60/%s/%s.ts", now.Add(-time.Hour).Format("2006-01-02:15-04"), id), http.StatusUnauthorized},
		"future start":   {fmt.Sprintf("/timeshift/portal/secret/60/%s/%s.ts", now.Add(time.Hour).Format("2006-01-02:15-04"), id), http.StatusNotFound},
		"too old":        {fmt.Sprintf("/timeshift/portal/secret/60/%s/%s.ts", now.Add(-8*24*time.Hour).Format("2006-01-02:15-04"), id), http.StatusNotFound},
		"no archive":     {fmt.Sprintf("/timeshift/portal/secret/60/%s/%s.ts", now.Add(-time.Hour).Format("2006-01-02:15-04"), fmt.Sprint(liveID(a.lib.Channels[2].Key))), http.StatusNotFound},
		"bad start":      {fmt.Sprintf("/timeshift/portal/secret/60/yesterday/%s.ts", id), http.StatusNotFound},
	}
	for name, tc := range cases {
		rec := httptest.NewRecorder()
		a.handleTimeshift(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != tc.code {
			t.Fatalf("%s: status = %d, want %d", name, rec.Code, tc.code)
		}
	}
}
