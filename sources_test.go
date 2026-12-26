package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestHideAnimeRemovesMoviesAndSeriesFromXtream(t *testing.T) {
	a := testApp()
	a.cfg.HideAnime = true
	a.cat.VODCategories = append(a.cat.VODCategories, category{ID: "11", Name: "Аниме"})
	a.cat.Movies = append(a.cat.Movies, movie{ID: "102", FID: "102", Name: "Фильм", CategoryID: "11", Genre: "Аниме"})
	a.cat.Series = append(a.cat.Series, series{ID: "203", FID: "203", Name: "Сериал", CategoryID: "20", Genre: "Комедия, Аниме"})
	a.cat.index()

	movies := a.xtreamMovies("")
	if len(movies) != 1 || movies[0]["name"] != "Film" {
		t.Fatalf("movies = %+v", movies)
	}
	shows := a.xtreamSeries("")
	if len(shows) != 1 || shows[0]["name"] != "Show" {
		t.Fatalf("series = %+v", shows)
	}
	for _, cat := range a.xtreamCategories(true) {
		if cat["category_name"] == "Аниме" {
			t.Fatal("anime category stayed visible")
		}
	}
	if a.xtreamMovieCount() != 1 || a.xtreamSeriesCount() != 1 {
		t.Fatalf("counts movies=%d series=%d", a.xtreamMovieCount(), a.xtreamSeriesCount())
	}
}

func TestSafeErrWhileHoldingLock(t *testing.T) {
	a := testApp()
	a.sources = &SourceStore{}
	if _, err := a.sources.add(sourceKindPlaylist, "Дом", "https://cdn.example/iptv/SECRETTOKEN/list.m3u"); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		done <- a.safeErrLocked(fmt.Errorf("download failed: https://cdn.example/iptv/SECRETTOKEN/list.m3u"))
	}()
	select {
	case got := <-done:
		if got != "download failed: [source]" {
			t.Fatalf("safe error = %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("safeErr deadlocked while holding the lock")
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
