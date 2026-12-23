package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParsePortalLink(t *testing.T) {
	got, err := parsePortalLink(" portal::[key:abc-123]http://portal.example/api/v1/ ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "abc-123" || got.URL != "http://portal.example/api/v1/" {
		t.Fatalf("parsed = %+v", got)
	}
	got, err = parsePortalLink("portal::%5Bkey:abc%5Dhttps://portal.example/api/v1/")
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "abc" {
		t.Fatalf("encoded key = %q", got.Key)
	}
	for _, invalid := range []string{
		"",
		"portal:[key:x]https://portal.example/api/",
		"portal::[key:]https://portal.example/api/",
		"portal::[key:x]file:///api/",
		"portal::[key:x]https://user:pass@portal.example/",
		"portal::[key:x]https://portal.example/#fragment",
	} {
		if _, err := parsePortalLink(invalid); err == nil {
			t.Fatalf("expected error for %q", invalid)
		}
	}
}

func TestPortalListAllFollowsNext(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["app"] != "ott-play" || body["key"] != "secret" {
			t.Fatalf("auth body = %#v", body)
		}
		offset := asInt(body["offset"])
		w.Header().Set("Content-Type", "application/json")
		if offset == 0 {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"type":  "category",
				"count": 3,
				"items": []map[string]any{
					{"type": "stream", "title": "A", "fid": 1, "request": map[string]any{"cmd": "flick", "fid": 1}},
					{"type": "stream", "title": "B", "fid": 2, "request": map[string]any{"cmd": "flick", "fid": 2}},
					{"type": "next", "request": map[string]any{"limit": 2, "offset": 2}},
				},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type":  "category",
			"count": 3,
			"items": []map[string]any{
				{"type": "stream", "title": "C", "fid": 3, "request": map[string]any{"cmd": "flick", "fid": 3}},
			},
		})
	}))
	defer srv.Close()

	client := newPortalClient(portalLink{Key: "secret", URL: srv.URL}, srv.Client())
	items, total, err := client.listAll(context.Background(), map[string]any{"cmd": "flicks", "fid": 10, "limit": 2})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(items) != 3 {
		t.Fatalf("got %d items total %d", len(items), total)
	}
	if calls != 2 {
		t.Fatalf("calls = %d", calls)
	}
}

func TestPortalListAllOverridesZeroLimit(t *testing.T) {
	var limits []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		limits = append(limits, asInt(body["limit"]))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"type":  "category",
			"count": 1,
			"items": []map[string]any{
				{"type": "stream", "title": "A", "fid": 1},
			},
		})
	}))
	defer srv.Close()

	client := newPortalClient(portalLink{Key: "secret", URL: srv.URL}, srv.Client())
	items, _, err := client.listAll(context.Background(), map[string]any{"cmd": "flicks", "fid": 1, "limit": 0, "offset": 0})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("items = %d", len(items))
	}
	if len(limits) != 1 || limits[0] != 300 {
		t.Fatalf("limits = %#v", limits)
	}
}

func TestPickStreamURLPrefersAuto(t *testing.T) {
	page := &portalPage{
		URL: "http://cdn.example/movie.m3u8",
		Variants: map[string]string{
			"720":  "http://cdn.example/720.m3u8",
			"auto": "http://cdn.example/auto.m3u8",
		},
	}
	if got := pickStreamURL(page); got != "http://cdn.example/auto.m3u8" {
		t.Fatalf("url = %q", got)
	}
}
