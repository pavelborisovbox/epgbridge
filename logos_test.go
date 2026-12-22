package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestLogoCachedAndServedFromDisk(t *testing.T) {
	var hits atomic.Int32
	png := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(png)
	}))
	defer srv.Close()

	dir := t.TempDir()
	cache := newLogoCache(dir)
	cache.SetSources(map[string]string{"9118": srv.URL + "/logo.png"})

	req := httptest.NewRequest(http.MethodGet, "/logo/9118", nil)
	rec := httptest.NewRecorder()
	cache.Serve(rec, req, "9118")
	if rec.Code != 200 {
		t.Fatalf("first status %d", rec.Code)
	}
	if hits.Load() != 1 {
		t.Fatalf("downloads %d", hits.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, logoHash(srv.URL+"/logo.png"))); err != nil {
		t.Fatal("logo file missing")
	}

	rec = httptest.NewRecorder()
	cache.Serve(rec, req, "9118")
	if rec.Code != 200 {
		t.Fatalf("second status %d", rec.Code)
	}
	if hits.Load() != 1 {
		t.Fatalf("second request downloaded again: %d", hits.Load())
	}
}

func TestLogoChangeDropsUnusedFile(t *testing.T) {
	dir := t.TempDir()
	cache := newLogoCache(dir)
	oldURL := "http://cdn.example/old.png"
	newURL := "http://cdn.example/new.png"
	if err := os.WriteFile(cache.pathFor(oldURL), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	cache.SetSources(map[string]string{"9118": oldURL})
	cache.SetSources(map[string]string{"9118": newURL})
	if _, err := os.Stat(cache.pathFor(oldURL)); !os.IsNotExist(err) {
		t.Fatal("old logo file still present")
	}
}
