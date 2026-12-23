package main

import "testing"

func TestClassifyAndSkip(t *testing.T) {
	if classifyItems("сериалы", []portalItem{{Type: "multistream"}}) != "series" {
		t.Fatal("series category")
	}
	if classifyItems("фильмы", []portalItem{{Type: "stream"}}) != "vod" {
		t.Fatal("vod category")
	}
	if classifyItems("Телепередачи", []portalItem{{Type: "stream"}}) != "series" {
		t.Fatal("tv category")
	}
	if !skipCategory("Продолжить просмотр") {
		t.Fatal("continue watching should be skipped")
	}
}

func TestParseSeasonEpisode(t *testing.T) {
	s, e := parseSeasonEpisode("Show S02E07")
	if s != 2 || e != 7 {
		t.Fatalf("got %d %d", s, e)
	}
	s, e = parseSeasonEpisode("Сезон 3 серия 12")
	if s != 3 || e != 12 {
		t.Fatalf("got %d %d", s, e)
	}
}

func TestParseDuration(t *testing.T) {
	if parseDuration("01:02:03") != 3723 {
		t.Fatal("hms")
	}
	if parseDuration("90") != 5400 {
		t.Fatal("minutes")
	}
}

func TestBetterPosterURLPrefersHighRes(t *testing.T) {
	got := betterPosterURL("http://portal.example/posters/l/p_1.jpg")
	if got != "http://portal.example/posters/h/p_1.jpg" {
		t.Fatalf("poster = %q", got)
	}
}

func TestFillEpisodeArtworkUsesSeriesCover(t *testing.T) {
	details := seriesDetails{
		Info:     series{Cover: "http://img/series.jpg"},
		Episodes: []episode{{ID: "1"}, {ID: "2", Icon: "http://img/ep.jpg"}},
	}
	if !fillEpisodeArtwork(&details) {
		t.Fatal("expected missing episode artwork to be filled")
	}
	if details.Episodes[0].Icon != "http://img/series.jpg" {
		t.Fatalf("fallback icon = %q", details.Episodes[0].Icon)
	}
	if details.Episodes[1].Icon != "http://img/ep.jpg" {
		t.Fatalf("existing icon overwritten: %q", details.Episodes[1].Icon)
	}
}

func TestStampAddedFromFIDUsesPortalOrder(t *testing.T) {
	cat := newCatalog()
	cat.Movies = []movie{
		{ID: "149603", FID: "149603", Added: "1798020036"},
		{ID: "28459", FID: "28459", Added: "1798020036"},
	}
	cat.Series = []series{
		{ID: "149548", FID: "149548", Year: "2025"},
		{ID: "132523", FID: "132523", Year: "2019"},
	}
	if !cat.stampAddedFromFID() {
		t.Fatal("expected fid stamps")
	}
	if cat.Movies[0].Added != "0000149603" || cat.Movies[1].Added != "0000028459" {
		t.Fatalf("movie added = %q %q", cat.Movies[0].Added, cat.Movies[1].Added)
	}
	if cat.Series[0].Added != "0000149548" || cat.Series[1].Added != "0000132523" {
		t.Fatalf("series added = %q %q", cat.Series[0].Added, cat.Series[1].Added)
	}
	if cat.Movies[0].Added <= cat.Movies[1].Added {
		t.Fatal("higher fid should sort as newer")
	}
	if cat.stampAddedFromFID() {
		t.Fatal("fid stamps should stay stable")
	}
}

func TestStripSecretURLs(t *testing.T) {
	cat := newCatalog()
	cat.Movies = []movie{{ID: "1", FallbackURL: "http://cdn.example/vod/secret-key/film.m3u8"}}
	cat.SeriesInfo = map[string]seriesDetails{
		"2": {Episodes: []episode{{ID: "3", FallbackURL: "http://cdn.example/vod/secret-key/ep.m3u8"}}},
	}
	if !cat.stripSecretURLs("secret-key") {
		t.Fatal("expected secrets to be stripped")
	}
	if cat.Movies[0].FallbackURL != "" {
		t.Fatal("movie fallback still contains secret")
	}
	if cat.SeriesInfo["2"].Episodes[0].FallbackURL != "" {
		t.Fatal("episode fallback still contains secret")
	}
}
