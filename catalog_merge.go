package main

import (
	"strings"
)

type catalogIndex struct {
	kinopoisk  map[string]bool
	imdb       map[string]bool
	tmdb       map[string]bool
	titleYears map[string]map[string]bool
}

func newCatalogIndex() *catalogIndex {
	return &catalogIndex{
		kinopoisk:  map[string]bool{},
		imdb:       map[string]bool{},
		tmdb:       map[string]bool{},
		titleYears: map[string]map[string]bool{},
	}
}

func catalogYear(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) >= 4 {
		year := raw[:4]
		if (year[0] == '1' && year[1] == '9') || (year[0] == '2' && year[1] == '0') {
			ok := true
			for i := 0; i < 4; i++ {
				if year[i] < '0' || year[i] > '9' {
					ok = false
					break
				}
			}
			if ok {
				return year
			}
		}
	}
	return ""
}

func catalogNameYear(name string) string {
	match := seriesYearTailRE.FindStringSubmatch(strings.TrimSpace(name))
	if len(match) == 0 {
		return ""
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, match[0])
	return catalogYear(digits)
}

func catalogMovieTitle(name string) string {
	text := strings.TrimSpace(name)
	for {
		next := strings.TrimSpace(seriesQualityTailRE.ReplaceAllString(text, ""))
		next = strings.TrimSpace(seriesYearTailRE.ReplaceAllString(next, ""))
		if next == text {
			break
		}
		text = next
	}
	return normalizeSeriesTitle(text)
}

func catalogSeriesTitle(name string) string {
	title := strings.TrimSpace(name)
	if card := parseSeriesCard(name); card.Title != "" {
		title = card.Title
	}
	return normalizeSeriesTitle(title)
}

func (idx *catalogIndex) add(title, year, kinopoisk, imdb, tmdb string) {
	if idx == nil || title == "" && kinopoisk == "" && imdb == "" && tmdb == "" {
		return
	}
	if kinopoisk != "" {
		idx.kinopoisk[kinopoisk] = true
	}
	if imdb != "" {
		idx.imdb[imdb] = true
	}
	if tmdb != "" {
		idx.tmdb[tmdb] = true
	}
	if title == "" {
		return
	}
	years := idx.titleYears[title]
	if years == nil {
		years = map[string]bool{}
		idx.titleYears[title] = years
	}
	years[year] = true
}

func (idx *catalogIndex) has(title, year, kinopoisk, imdb, tmdb string) bool {
	if idx == nil {
		return false
	}
	if kinopoisk != "" && idx.kinopoisk[kinopoisk] {
		return true
	}
	if imdb != "" && idx.imdb[imdb] {
		return true
	}
	if tmdb != "" && idx.tmdb[tmdb] {
		return true
	}
	years := idx.titleYears[title]
	if title == "" || len(years) == 0 {
		return false
	}
	if year != "" && years[year] {
		return true
	}
	if year != "" {
		return years[""]
	}
	return true
}

func (a *app) movieIdentity(item movie) (title, year, kinopoisk, imdb, tmdb string) {
	year = catalogYear(item.Year)
	if year == "" {
		year = catalogNameYear(item.Name)
	}
	return catalogMovieTitle(item.Name), year, tmdbExternalID(item.KinopoiskID), normalizeIMDbID(item.IMDbID), a.tmdbIDFor(false, item.ID)
}

func (a *app) seriesIdentity(item series) (title, year, kinopoisk, imdb, tmdb string) {
	year = catalogYear(item.Year)
	if year == "" {
		year = catalogNameYear(item.Name)
	}
	return catalogSeriesTitle(item.Name), year, tmdbExternalID(item.KinopoiskID), normalizeIMDbID(item.IMDbID), a.tmdbIDFor(true, item.ID)
}

func kinoCatalogReady(v *kinoVOD) bool {
	return v != nil && (len(v.movies) > 0 || len(v.series) > 0)
}

func (a *app) catalogMovies() []movie {
	kino := a.kinoSource().snapshot().vod
	extra := a.uspehSource().snapshot().vod
	a.vodMu.RLock()
	var portal []movie
	if cat := a.visibleCatalogLocked(); cat != nil {
		portal = append(portal, cat.vodMovies()...)
	}
	a.vodMu.RUnlock()

	out := make([]movie, 0, len(portal))
	idx := newCatalogIndex()
	primary := kinoCatalogReady(kino)
	if kino != nil {
		for _, group := range [][]movie{kino.freshMovies, kino.popMovies, kino.movies} {
			for _, item := range group {
				out = append(out, item)
				title, year, kp, imdb, tmdb := a.movieIdentity(item)
				idx.add(title, year, kp, imdb, tmdb)
			}
		}
	}
	addMissing := func(items []movie) {
		for _, item := range items {
			title, year, kp, imdb, tmdb := a.movieIdentity(item)
			if primary && idx.has(title, year, kp, imdb, tmdb) {
				continue
			}
			out = append(out, item)
			idx.add(title, year, kp, imdb, tmdb)
		}
	}
	addMissing(portal)
	if extra != nil {
		addMissing(extra.movies)
	}
	return out
}

func (a *app) catalogSeries() ([]series, map[string]map[string]bool) {
	kino := a.kinoSource().snapshot().vod
	extra := a.uspehSource().snapshot().vod
	var portal []series
	var groups map[string]map[string]bool
	a.vodMu.RLock()
	if cat := a.visibleCatalogLocked(); cat != nil {
		portal = append(portal, cat.Grouped...)
		groups = cat.GroupCategories
	}
	a.vodMu.RUnlock()

	out := make([]series, 0, len(portal))
	idx := newCatalogIndex()
	primary := kinoCatalogReady(kino)
	if kino != nil {
		for _, group := range [][]series{kino.freshSeries, kino.popSeries, kino.series} {
			for _, item := range group {
				out = append(out, item)
				title, year, kp, imdb, tmdb := a.seriesIdentity(item)
				idx.add(title, year, kp, imdb, tmdb)
			}
		}
	}
	addMissing := func(items []series) {
		for _, item := range items {
			title, year, kp, imdb, tmdb := a.seriesIdentity(item)
			if primary && idx.has(title, year, kp, imdb, tmdb) {
				continue
			}
			out = append(out, item)
			idx.add(title, year, kp, imdb, tmdb)
		}
	}
	addMissing(portal)
	if extra != nil {
		addMissing(extra.series)
	}
	return out, groups
}
