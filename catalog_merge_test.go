package main

import (
	"testing"
)

func TestKinoCatalogKeepsMissingTitlesFromOtherSources(t *testing.T) {
	a := testApp()
	a.cat.Movies = []movie{
		{ID: "101", FID: "101", Name: "Фильм", CategoryID: "10", Year: "2020"},
		{ID: "102", FID: "102", Name: "Только портал", CategoryID: "10", Year: "2018"},
		{ID: "103", FID: "103", Name: "Фильм", CategoryID: "11", Year: "1999"},
	}
	a.cat.VODCategories = []category{
		{ID: "10", Name: "фильмы"},
		{ID: "11", Name: "классика"},
	}
	a.cat.Series = []series{
		{ID: "202", FID: "202", Name: "Сериал", CategoryID: "20", Year: "2021"},
		{ID: "203", FID: "203", Name: "Сериал. Сезон 2.", CategoryID: "20", Year: "2021"},
		{ID: "204", FID: "204", Name: "Только портал сериал", CategoryID: "21", Year: "2017"},
	}
	a.cat.SeriesCategories = []category{
		{ID: "20", Name: "сериалы"},
		{ID: "21", Name: "архив"},
	}
	a.cat.index()

	kinoMovie := movie{ID: kinoID("movie", "10"), Name: "Фильм", CategoryID: kinoID("category", "movie"), Year: "2020"}
	kinoShow := series{ID: kinoID("series", "20"), Name: "Сериал", CategoryID: kinoID("category", "serial"), Year: "2021"}
	a.kino = &kinoClient{data: kinoData{vod: &kinoVOD{
		movies:     []movie{kinoMovie},
		series:     []series{kinoShow},
		movieCats:  []category{{ID: kinoMovie.CategoryID, Name: kinoName}},
		seriesCats: []category{{ID: kinoShow.CategoryID, Name: kinoName}},
		byID:       map[string]movie{kinoMovie.ID: kinoMovie},
		shows:      map[string]series{kinoShow.ID: kinoShow},
	}}}

	uspehMovie := movie{ID: uspehID("movie", "1"), Name: "Только портал", CategoryID: uspehID("category", "movie"), Year: "2018"}
	uspehOnly := movie{ID: uspehID("movie", "2"), Name: "Только успех", CategoryID: uspehID("category", "movie"), Year: "2016"}
	uspehSeries := series{ID: uspehID("series", "3"), Name: "Сериал", CategoryID: uspehID("category", "series"), Year: "2021"}
	a.uspeh = &uspehClient{data: uspehData{vod: &uspehVOD{
		movies: []movie{uspehMovie, uspehOnly},
		series: []series{uspehSeries},
		byID:   map[string]movie{uspehMovie.ID: uspehMovie, uspehOnly.ID: uspehOnly},
		shows:  map[string]uspehShow{uspehSeries.ID: {info: uspehSeries, count: 1}},
	}}}

	movies := a.xtreamMovies("")
	if len(movies) != 4 {
		t.Fatalf("movies = %+v", movies)
	}
	var primary, classic, portalOnly, uspehOnlyKept bool
	for _, item := range movies {
		switch item["name"] {
		case "Фильм":
			if item["stream_id"] == atoiDefault(kinoMovie.ID) {
				primary = true
			} else if item["category_id"] == "11" {
				classic = true
			} else {
				t.Fatalf("duplicate movie kept from another catalog: %+v", item)
			}
		case "Только портал":
			if item["category_id"] != "10" {
				t.Fatalf("uspeh copy replaced the portal title: %+v", item)
			}
			portalOnly = true
		case "Только успех":
			uspehOnlyKept = true
		}
	}
	if !primary || !classic || !portalOnly || !uspehOnlyKept {
		t.Fatalf("movies = %+v", movies)
	}

	shows := a.xtreamSeries("")
	if len(shows) != 2 {
		t.Fatalf("series = %+v", shows)
	}
	if shows[0]["name"] != "Сериал" || shows[0]["series_id"] != atoiDefault(kinoShow.ID) {
		t.Fatalf("primary series = %+v", shows[0])
	}
	if shows[1]["name"] != "Только портал сериал" {
		t.Fatalf("missing series = %+v", shows[1])
	}

	movieCats := map[string]bool{}
	for _, cat := range a.xtreamCategories(true) {
		movieCats[cat["category_name"].(string)] = true
	}
	if !movieCats[kinoName] || !movieCats["фильмы"] || !movieCats["классика"] || !movieCats[uspehName] {
		t.Fatalf("movie categories = %v", movieCats)
	}
	seriesCats := map[string]bool{}
	for _, cat := range a.xtreamCategories(false) {
		seriesCats[cat["category_name"].(string)] = true
	}
	if !seriesCats[kinoName] || seriesCats["сериалы"] || !seriesCats["архив"] || seriesCats[uspehName] {
		t.Fatalf("series categories = %v", seriesCats)
	}
	if a.xtreamMovieCount() != 4 || a.xtreamSeriesCount() != 2 {
		t.Fatalf("counts movies=%d series=%d", a.xtreamMovieCount(), a.xtreamSeriesCount())
	}
}

func TestOtherCatalogsStayCompleteWithoutKino(t *testing.T) {
	a := testApp()
	a.uspeh = &uspehClient{data: uspehData{vod: &uspehVOD{
		movies: []movie{{ID: uspehID("movie", "9"), Name: "Film", CategoryID: uspehID("category", "movie")}},
	}}}
	if got := a.xtreamMovies(""); len(got) != 2 {
		t.Fatalf("movies without kinopub = %+v", got)
	}
}
