package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSettingsCheckKeys(t *testing.T) {
	kp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-KEY") != "kp-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"films": []any{}})
	}))
	defer kp.Close()

	a := testApp()
	a.cfg.KinopoiskAPIKey = "kp-secret"
	a.cfg.KinopoiskBaseURL = kp.URL
	a.client = kp.Client()

	req := httptest.NewRequest(http.MethodPost, "/api/settings/check", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	a.handleSettingsCheck(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "kp-secret") {
		t.Fatal("key leaked")
	}
	var payload map[string]map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["kinopoisk"]["ok"] != true {
		t.Fatalf("kinopoisk = %#v", payload["kinopoisk"])
	}
	if payload["tmdb"]["ok"] != false {
		t.Fatalf("tmdb = %#v", payload["tmdb"])
	}
}
