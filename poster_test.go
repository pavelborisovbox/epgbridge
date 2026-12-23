package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlayerImageURLFollowsRedirect(t *testing.T) {
	var finalURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/images/posters/kp/1.jpg", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, finalURL, http.StatusFound)
	})
	mux.HandleFunc("/poster.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte{0x89, 0x50, 0x4e, 0x47})
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	finalURL = server.URL + "/poster.png"

	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.client = server.Client()
	a.loadPosterCache()

	got := a.playerImageURL(server.URL + "/images/posters/kp_small/1.jpg")
	if got != finalURL {
		t.Fatalf("resolved = %q", got)
	}
	if cached := a.playerImageURL(server.URL + "/images/posters/kp/1.jpg"); cached != finalURL {
		t.Fatalf("cached = %q", cached)
	}
}

func TestSeriesInfoUsesResolvedPoster(t *testing.T) {
	var finalURL string
	mux := http.NewServeMux()
	mux.HandleFunc("/images/posters/kp/77.jpg", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, finalURL, http.StatusMovedPermanently)
	})
	mux.HandleFunc("/final.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte{0xff, 0xd8, 0xff})
	})
	images := httptest.NewServer(mux)
	defer images.Close()
	finalURL = images.URL + "/final.jpg"

	kp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"films": []map[string]any{{
				"filmId":    77,
				"nameRu":    "Show",
				"type":      "TV_SERIES",
				"posterUrl": images.URL + "/images/posters/kp/77.jpg",
			}},
		})
	}))
	defer kp.Close()

	a := testApp()
	a.cfg.DataDir = t.TempDir()
	a.cfg.KinopoiskAPIKey = "kp-secret"
	a.cfg.KinopoiskBaseURL = kp.URL
	a.client = images.Client()
	a.loadKinopoiskCache()
	a.loadPosterCache()

	req := httptest.NewRequest(http.MethodGet, "/player_api.php?username=portal&password=secret&action=get_series_info&series_id=202", nil)
	rec := httptest.NewRecorder()
	a.handlePlayerAPI(rec, req)
	var info map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["info"].(map[string]any)["cover"] != finalURL {
		t.Fatalf("cover = %#v", info["info"].(map[string]any)["cover"])
	}
}
