package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sampleItems() []playlistEntry {
	return []playlistEntry{
		{Name: "РЖД ТВ", URL: "https://provider.example/iptv/token/9118/index.m3u8", Group: "новые каналы", Duration: "0", TvgRec: "7"},
		{Name: "Матч! Игра HD orig", URL: "https://provider.example/iptv/token/9034/index.m3u8", Group: "новые каналы", Duration: "0", TvgRec: "7"},
		{Name: "Скрытый", URL: "https://provider.example/iptv/token/1/index.m3u8", Group: "взрослые", Duration: "0", TvgRec: "0"},
	}
}

func sampleIndex() nameIndex {
	return buildNameIndex([]epgChannel{
		{ID: "2471", Names: []string{"РЖД ТВ"}, Icon: "http://epg.one/img2/2471.png"},
		{ID: "2050", Names: []string{"Матч! Игра HD orig"}, Icon: "http://epg.one/img2/2050.png"},
	})
}

func TestRefreshDoesNotOverwriteUserEdits(t *testing.T) {
	lib := newLibrary()
	lib.ApplyPlaylist(sampleItems())
	lib.MatchChannels(sampleIndex(), nil, matchModeMissing, false)

	name := "РЖД"
	group, err := lib.CreateGroup("Мои")
	if err != nil {
		t.Fatal(err)
	}
	hidden := true
	logo := "http://cdn.example/custom.png"
	number := 15
	if err := lib.UpdateChannel("9118", channelPatch{
		Name:    &name,
		GroupID: &group.ID,
		Hidden:  &hidden,
		Logo:    &logo,
		Number:  &number,
	}); err != nil {
		t.Fatal(err)
	}
	if err := lib.BindEPG("9034", "2050"); err != nil {
		t.Fatal(err)
	}
	if err := lib.HideGroup(lib.groupBySource("взрослые").ID, true); err != nil {
		t.Fatal(err)
	}

	updated := []playlistEntry{
		{Name: "РЖД ТВ HD", URL: "https://provider.example/iptv/newtoken/9118/index.m3u8", Group: "кино", Duration: "0", TvgRec: "3"},
		{Name: "Матч! Игра HD orig", URL: "https://provider.example/iptv/newtoken/9034/index.m3u8", Group: "спорт", Duration: "0", TvgRec: "7"},
		{Name: "Скрытый", URL: "https://provider.example/iptv/newtoken/1/index.m3u8", Group: "взрослые", Duration: "0", TvgRec: "0"},
		{Name: "Новый канал", URL: "https://provider.example/iptv/newtoken/777/index.m3u8", Group: "взрослые", Duration: "0", TvgRec: "0"},
	}
	newKeys := lib.ApplyPlaylist(updated)
	if len(newKeys) != 1 || newKeys[0] != "777" {
		t.Fatalf("new keys: %v", newKeys)
	}

	got := lib.channelByKey("9118")
	if lib.displayName(*got) != "РЖД" {
		t.Fatalf("name overwritten: %+v", got)
	}
	if got.GroupID != group.ID {
		t.Fatalf("group overwritten: %+v", got)
	}
	if !got.Hidden {
		t.Fatal("hidden flag lost")
	}
	if !got.LogoOverride || got.Logo != logo {
		t.Fatalf("logo overwritten: %+v", got)
	}
	if got.Number == nil || *got.Number != 15 {
		t.Fatalf("number overwritten: %+v", got)
	}
	if got.URL != "https://provider.example/iptv/newtoken/9118/index.m3u8" {
		t.Fatalf("url not updated: %s", got.URL)
	}
	if got.TvgID != "2471" {
		t.Fatalf("auto tvg-id lost: %+v", got)
	}

	manual := lib.channelByKey("9034")
	if manual.TvgID != "2050" || manual.EPGMode != epgModeManual {
		t.Fatalf("manual epg lost: %+v", manual)
	}

	adult := lib.groupBySource("взрослые")
	if adult == nil || !adult.Hidden {
		t.Fatal("hidden group lost")
	}
	added := lib.channelByKey("777")
	if added == nil || !added.IsNew || added.GroupID != adult.ID {
		t.Fatalf("new channel placement: %+v", added)
	}

	out := lib.VisibleOutput(sampleIndex(), "http://tvbox.local:8080")
	for _, item := range out {
		if item.Key == "9118" || item.Key == "1" || item.Key == "777" {
			t.Fatalf("hidden channel leaked: %+v", item)
		}
		if item.Entry.URL != lib.channelByKey(item.Key).URL {
			t.Fatalf("direct url changed: %+v", item)
		}
	}
}

func TestMissingChannelKeepsEditsUntilReturn(t *testing.T) {
	lib := newLibrary()
	lib.ApplyPlaylist(sampleItems())
	name := "РЖД"
	if err := lib.UpdateChannel("9118", channelPatch{Name: &name}); err != nil {
		t.Fatal(err)
	}

	lib.ApplyPlaylist(sampleItems()[1:])
	gone := lib.channelByKey("9118")
	if gone == nil || gone.Available {
		t.Fatalf("missing channel should stay unavailable: %+v", gone)
	}
	if lib.displayName(*gone) != "РЖД" {
		t.Fatal("edits lost while missing")
	}
	for _, item := range lib.VisibleOutput(sampleIndex(), "http://tvbox.local:8080") {
		if item.Key == "9118" {
			t.Fatal("missing channel still in output")
		}
	}

	lib.ApplyPlaylist(sampleItems())
	back := lib.channelByKey("9118")
	if back == nil || !back.Available {
		t.Fatal("channel did not return")
	}
	if lib.displayName(*back) != "РЖД" {
		t.Fatal("edits not restored")
	}
}

func TestMatchButtonKeepsManualBinding(t *testing.T) {
	lib := newLibrary()
	lib.ApplyPlaylist(sampleItems())
	if err := lib.BindEPG("9118", "2050"); err != nil {
		t.Fatal(err)
	}
	if err := lib.BindEPG("9034", ""); err != nil {
		t.Fatal(err)
	}
	lib.MatchChannels(sampleIndex(), nil, matchModeAuto, false)
	if lib.channelByKey("9118").TvgID != "2050" || lib.channelByKey("9118").EPGMode != epgModeManual {
		t.Fatalf("manual overwritten: %+v", lib.channelByKey("9118"))
	}
	if lib.channelByKey("9034").TvgID != "" || lib.channelByKey("9034").EPGMode != epgModeCleared {
		t.Fatalf("cleared epg rematched: %+v", lib.channelByKey("9034"))
	}
}

func TestLibrarySaveIsAtomicAndKeepsBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "library.json")
	lib := newLibrary()
	lib.ApplyPlaylist(sampleItems())
	if err := saveLibrary(path, lib); err != nil {
		t.Fatal(err)
	}
	name := "РЖД"
	_ = lib.UpdateChannel("9118", channelPatch{Name: &name})
	if err := saveLibrary(path, lib); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatal("backup missing")
	}
	loaded, err := loadLibrary(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.displayName(*loaded.channelByKey("9118")) != "РЖД" {
		t.Fatal("reload lost edits")
	}
}

func TestOutputPlaylistKeepsDirectURLAndTvgID(t *testing.T) {
	lib := newLibrary()
	lib.ApplyPlaylist(sampleItems())
	lib.MatchChannels(sampleIndex(), nil, matchModeMissing, false)
	items := lib.VisibleOutput(sampleIndex(), "http://tvbox.local:8080")
	var bld strings.Builder
	entries := make([]playlistEntry, len(items))
	for i, item := range items {
		entries[i] = item.Entry
	}
	if err := writeM3U(&bld, entries, "http://tvbox.local:8080/epg.xml.gz"); err != nil {
		t.Fatal(err)
	}
	out := bld.String()
	if !strings.Contains(out, `tvg-id="2471"`) || !strings.Contains(out, "https://provider.example/iptv/token/9118/index.m3u8") {
		t.Fatalf("output playlist:\n%s", out)
	}
	if !strings.Contains(out, "http://tvbox.local:8080/logo/9118") {
		t.Fatalf("local logo missing:\n%s", out)
	}
}
