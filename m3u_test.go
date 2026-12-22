package main

import (
	"strings"
	"testing"
)

func TestParseM3UKeepsDirectURLAndGroup(t *testing.T) {
	src := `#EXTM3U url-tvg="http://cdn.epg.one/epg.xml.gz"
#EXTINF:0 tvg-rec="7",РЖД ТВ
#EXTGRP:новые каналы
https://provider.example/iptv/token/9118/index.m3u8
#EXTINF:-1 tvg-id="keep" tvg-name="Матч!",Матч! Игра HD orig
https://provider.example/iptv/token/9034/index.m3u8
`
	pl, err := parseM3U(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Items) != 2 {
		t.Fatalf("got %d items", len(pl.Items))
	}
	if pl.Items[0].Name != "РЖД ТВ" || pl.Items[0].Group != "новые каналы" {
		t.Fatalf("first item: %+v", pl.Items[0])
	}
	if pl.Items[0].URL != "https://provider.example/iptv/token/9118/index.m3u8" {
		t.Fatalf("url rewritten: %s", pl.Items[0].URL)
	}
	if pl.Items[0].TvgRec != "7" {
		t.Fatalf("tvg-rec lost: %+v", pl.Items[0])
	}
	if pl.Items[1].TvgID != "keep" {
		t.Fatalf("existing tvg-id lost: %+v", pl.Items[1])
	}
}

func TestMatchByDisplayName(t *testing.T) {
	channels := []epgChannel{
		{ID: "2471", Names: []string{"РЖД ТВ"}, Icon: "http://epg.one/img2/2471.png"},
		{ID: "2050", Names: []string{"Матч! Игра HD orig", "Матч Игра"}},
	}
	idx := buildNameIndex(channels)
	if ch, ok := lookupChannel(idx, "РЖД ТВ"); !ok || ch.ID != "2471" {
		t.Fatalf("exact match failed: %+v", ch)
	}
	if ch, ok := lookupChannel(idx, "матч! игра hd orig"); !ok || ch.ID != "2050" {
		t.Fatalf("folded match failed: %+v", ch)
	}
	if _, ok := lookupChannel(idx, "Нет такого канала"); ok {
		t.Fatal("unexpected match")
	}
}

func TestWriteM3UPutsEPGAndDirectURL(t *testing.T) {
	var b strings.Builder
	err := writeM3U(&b, []playlistEntry{{
		Name:     "РЖД ТВ",
		URL:      "https://provider.example/live",
		Duration: "0",
		Group:    "новые каналы",
		TvgID:    "2471",
		TvgRec:   "7",
		TvgChno:  "12",
		Logo:     "http://tvbox.local:8080/logo/9118",
	}}, "http://tvbox.local:8080/epg.xml.gz")
	if err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		`url-tvg="http://tvbox.local:8080/epg.xml.gz"`,
		`tvg-id="2471"`,
		`tvg-chno="12"`,
		`tvg-logo="http://tvbox.local:8080/logo/9118"`,
		`group-title="новые каналы"`,
		"https://provider.example/live",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
}

func TestChannelKeyUsesProviderID(t *testing.T) {
	got := channelKey("https://provider.example/iptv/token/9118/index.m3u8")
	if got != "9118" {
		t.Fatalf("got %s", got)
	}
}
