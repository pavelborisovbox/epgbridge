package main

import (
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
