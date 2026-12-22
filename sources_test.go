package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMaskSourceURLHidesToken(t *testing.T) {
	got := maskSourceURL("https://cdn.example/iptv/SECRETTOKEN/10029/index.m3u")
	if got != "https://cdn.example/…/index.m3u" {
		t.Fatalf("masked %s", got)
	}
	if got == "https://cdn.example/iptv/SECRETTOKEN/10029/index.m3u" {
		t.Fatal("token leaked")
	}
}

func TestSourcesPersistAndHideURL(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sources.json")
	store := &SourceStore{}
	src, err := store.add(sourceKindPlaylist, "Дом", "https://cdn.example/iptv/SECRETTOKEN/list.m3u")
	if err != nil {
		t.Fatal(err)
	}
	if err := saveSources(path, store); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("sources.json is too open: %v", info.Mode())
	}
	loaded, err := loadSources(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Playlists) != 1 || loaded.Playlists[0].ID != src.ID {
		t.Fatalf("loaded %+v", loaded.Playlists)
	}
	view := loaded.publicView()
	raw, _ := view["playlists"].([]map[string]any)
	if len(raw) != 1 {
		t.Fatalf("view %+v", view)
	}
	if _, ok := raw[0]["url"]; ok {
		t.Fatal("public view leaked url")
	}
}

func TestMultiplePlaylistsKeepSeparateKeys(t *testing.T) {
	lib := newLibrary()
	lib.ApplyPlaylists([]playlistBatch{
		{PlaylistID: "aaa", Items: []playlistEntry{{Name: "РЖД ТВ", URL: "https://a.example/1/9118/index.m3u8", Group: "новости"}}},
		{PlaylistID: "bbb", Items: []playlistEntry{{Name: "РЖД ТВ копия", URL: "https://b.example/2/9118/index.m3u8", Group: "кино"}}},
	})
	if lib.channelByKey("aaa:9118") == nil || lib.channelByKey("bbb:9118") == nil {
		t.Fatalf("keys collided: %+v", lib.Channels)
	}
	if len(lib.Channels) != 2 {
		t.Fatalf("channels %d", len(lib.Channels))
	}
}
