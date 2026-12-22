package main

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlaylistImportWritesTvgIDWhenEPGAlreadyLoaded(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sources"), 0o755); err != nil {
		t.Fatal(err)
	}

	a := &app{
		cfg:     config{DataDir: dir, Listen: "127.0.0.1:18080"},
		lib:     newLibrary(),
		sources: &SourceStore{},
		logos:   newLogoCache(filepath.Join(dir, "logos")),
	}

	playlist, err := a.sources.add(sourceKindPlaylist, "Дом", "file:///tmp/playlist.m3u")
	if err != nil {
		t.Fatal(err)
	}
	epg, err := a.sources.add(sourceKindEPG, "Гид", "file:///tmp/epg.xml")
	if err != nil {
		t.Fatal(err)
	}

	playlistBody := `#EXTM3U
#EXTINF:0 tvg-rec="7",РЖД ТВ
#EXTGRP:новые каналы
https://provider.example/iptv/token/9118/index.m3u8
#EXTINF:0 tvg-rec="7",Матч! Игра HD orig
#EXTGRP:спорт
https://provider.example/iptv/token/9034/index.m3u8
`
	epgBody := `<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="2471"><display-name>РЖД ТВ</display-name></channel>
  <channel id="2050"><display-name>Матч! Игра HD orig</display-name></channel>
  <programme start="20261223000000 +0300" stop="20261223010000 +0300" channel="2471"><title>Новости</title></programme>
  <programme start="20261223000000 +0300" stop="20261223010000 +0300" channel="2050"><title>Матч</title></programme>
</tv>
`
	if err := os.WriteFile(a.playlistCache(playlist.ID), []byte(playlistBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.epgCache(epg.ID), []byte(epgBody), 0o644); err != nil {
		t.Fatal(err)
	}

	idx, err := a.loadEPGIndex()
	if err != nil {
		t.Fatal(err)
	}
	a.epgIndex = idx

	if err := a.applyPlaylistFiles(false); err != nil {
		t.Fatal(err)
	}

	wantRZD := epgChannelID(epg.ID, "2471")
	wantMatch := epgChannelID(epg.ID, "2050")
	got := a.lib.channelByKey(playlist.ID + ":9118")
	if got == nil || got.TvgID != wantRZD {
		t.Fatalf("РЖД ТВ tvg-id: %+v", got)
	}
	got = a.lib.channelByKey(playlist.ID + ":9034")
	if got == nil || got.TvgID != wantMatch {
		t.Fatalf("Матч tvg-id: %+v", got)
	}

	if err := a.rebuildPlaylist(); err != nil {
		t.Fatal(err)
	}
	if err := a.rebuildEPGIfReady(); err != nil {
		t.Fatal(err)
	}

	out, err := os.ReadFile(a.playlistOut())
	if err != nil {
		t.Fatal(err)
	}
	text := string(out)
	if !strings.Contains(text, `tvg-id="`+wantRZD+`"`) || !strings.Contains(text, `tvg-id="`+wantMatch+`"`) {
		t.Fatalf("output playlist missing tvg-id:\n%s", text)
	}
	if !strings.Contains(text, "https://provider.example/iptv/token/9118/index.m3u8") {
		t.Fatalf("direct url lost:\n%s", text)
	}

	f, err := os.Open(a.epgOut())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	epgOut, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(epgOut), `<channel id="`+wantRZD+`">`) {
		t.Fatalf("filtered epg missing channel:\n%s", epgOut)
	}
}
