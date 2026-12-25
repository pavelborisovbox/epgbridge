package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestStartupUsesFreshPlaylistAndEPGCache(t *testing.T) {
	a, hits := cachedStartupApp(t, time.Now().Add(-time.Hour), time.Now().Add(-time.Hour))
	a.startupRefresh()
	if hits.Load() != 0 {
		t.Fatalf("startup downloaded sources %d times", hits.Load())
	}
	if len(a.lib.Channels) != 1 {
		t.Fatalf("channels = %d", len(a.lib.Channels))
	}
}

func TestStartupRefreshesStalePlaylistCache(t *testing.T) {
	a, hits := cachedStartupApp(t, time.Now().Add(-7*time.Hour), time.Now().Add(-time.Hour))
	a.startupRefresh()
	if hits.Load() == 0 {
		t.Fatal("stale playlist cache was not refreshed")
	}
}

func cachedStartupApp(t *testing.T, playlistOK, epgOK time.Time) (*app, *atomic.Int32) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sources"), 0o755); err != nil {
		t.Fatal(err)
	}

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/playlist.m3u":
			_, _ = w.Write([]byte("#EXTM3U\n#EXTINF:0,Первый\n#EXTGRP:новости\nhttps://provider.example/1.m3u8\n"))
		case "/epg.xml":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><tv><channel id="one"><display-name>Первый</display-name></channel><programme start="20261225000000 +0300" stop="20261225010000 +0300" channel="one"><title>Новости</title></programme></tv>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	a := &app{
		cfg: config{
			DataDir:              dir,
			PublicURL:            "http://127.0.0.1:18080",
			PlaylistRefreshEvery: 6 * time.Hour,
			EPGRefreshEvery:      12 * time.Hour,
		},
		client:  srv.Client(),
		lib:     newLibrary(),
		sources: &SourceStore{},
		logos:   newLogoCache(filepath.Join(dir, "logos")),
	}
	playlist, err := a.sources.add(sourceKindPlaylist, "Дом", srv.URL+"/playlist.m3u")
	if err != nil {
		t.Fatal(err)
	}
	epg, err := a.sources.add(sourceKindEPG, "Гид", srv.URL+"/epg.xml")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.playlistCache(playlist.ID), []byte("#EXTM3U\n#EXTINF:0,Первый\n#EXTGRP:новости\nhttps://provider.example/1.m3u8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.epgCache(epg.ID), []byte(`<?xml version="1.0"?><tv><channel id="one"><display-name>Первый</display-name></channel><programme start="20261225000000 +0300" stop="20261225010000 +0300" channel="one"><title>Новости</title></programme></tv>`), 0o644); err != nil {
		t.Fatal(err)
	}
	idx, err := a.loadEPGIndex()
	if err != nil {
		t.Fatal(err)
	}
	a.epgIndex = idx
	if err := a.applyPlaylistFiles(true); err != nil {
		t.Fatal(err)
	}
	if err := a.rebuildPlaylist(); err != nil {
		t.Fatal(err)
	}
	if err := a.rebuildEPG(); err != nil {
		t.Fatal(err)
	}
	a.status.PlaylistOK = playlistOK
	a.status.EPGOK = epgOK
	a.status.Ready = true
	return a, &hits
}
