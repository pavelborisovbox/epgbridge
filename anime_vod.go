package main

func (a *app) hideAnimeVOD() bool {
	return a.currentConfig().HideAnime
}

func (a *app) hideAnimeKids() bool {
	return a.currentConfig().HideAnimeKids
}

func (a *app) hideAnimeForRole(role string) bool {
	if role == xtreamRoleKids {
		return a.hideAnimeKids()
	}
	return a.hideAnimeVOD()
}

func animeVOD(name, genre, category string) bool {
	return isAnimeText(name, genre, category)
}

func (a *app) vodCategoryNames(vod bool) map[string]string {
	names := map[string]string{}
	a.vodMu.RLock()
	if cat := a.visibleCatalogLocked(); cat != nil {
		cats := cat.SeriesCategories
		if vod {
			cats = cat.vodCategories()
		}
		for _, item := range cats {
			names[item.ID] = item.Name
		}
	}
	a.vodMu.RUnlock()
	if extra := a.kinoSource().snapshot().vod; extra != nil {
		cats := extra.seriesCats
		if vod {
			cats = extra.movieCats
		}
		for _, item := range cats {
			names[item.ID] = item.Name
		}
	}
	return names
}

func (a *app) animeMovieHidden(item movie, categories map[string]string) bool {
	return a.hideAnimeVOD() && animeVOD(item.Name, item.Genre, categories[item.CategoryID])
}

func (a *app) animeSeriesHidden(item series, categories map[string]string) bool {
	return a.hideAnimeVOD() && animeVOD(item.Name, item.Genre, categories[item.CategoryID])
}

func (a *app) kidsAnimeMovieHidden(item movie, categories map[string]string) bool {
	return a.hideAnimeKids() && animeVOD(item.Name, item.Genre, categories[item.CategoryID])
}

func (a *app) kidsAnimeSeriesHidden(item series, categories map[string]string) bool {
	return a.hideAnimeKids() && animeVOD(item.Name, item.Genre, categories[item.CategoryID])
}

func (a *app) xtreamMovieCount() int {
	extra := a.uspehSource().snapshot().vod
	kino := a.kinoSource().snapshot().vod
	categories := a.vodCategoryNames(true)
	a.vodMu.RLock()
	defer a.vodMu.RUnlock()
	var movies []movie
	if cat := a.visibleCatalogLocked(); cat != nil {
		movies = append(movies, cat.vodMovies()...)
	}
	if extra != nil {
		movies = append(movies, extra.movies...)
	}
	if kino != nil {
		movies = append(movies, kino.freshMovies...)
		movies = append(movies, kino.popMovies...)
		movies = append(movies, kino.movies...)
	}
	seen := make(map[string]bool, len(movies))
	n := 0
	for _, item := range movies {
		if seen[item.ID] || a.animeMovieHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		n++
	}
	return n
}

func (a *app) xtreamSeriesCount() int {
	var items []series
	a.vodMu.RLock()
	if cat := a.visibleCatalogLocked(); cat != nil {
		items = append(items, cat.Grouped...)
	}
	a.vodMu.RUnlock()
	if extra := a.uspehSource().snapshot().vod; extra != nil {
		items = append(items, extra.series...)
	}
	if extra := a.kinoSource().snapshot().vod; extra != nil {
		items = append(items, extra.freshSeries...)
		items = append(items, extra.popSeries...)
		items = append(items, extra.series...)
	}
	categories := a.vodCategoryNames(false)
	seen := make(map[string]bool, len(items))
	n := 0
	for _, item := range items {
		if seen[item.ID] || a.animeSeriesHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		n++
	}
	return n
}

func (a *app) animeMovieIDHidden(id string) bool {
	return a.animeMovieIDHiddenFor(id, a.hideAnimeVOD())
}

func (a *app) animeMovieIDHiddenFor(id string, hide bool) bool {
	if !hide || id == "" {
		return false
	}
	categories := a.vodCategoryNames(true)
	if extra := a.uspehSource().snapshot().vod; extra != nil {
		if item, ok := extra.byID[id]; ok {
			return animeVOD(item.Name, item.Genre, categories[item.CategoryID])
		}
	}
	if extra := a.kinoSource().snapshot().vod; extra != nil {
		if item, ok := extra.byID[id]; ok {
			return animeVOD(item.Name, item.Genre, categories[item.CategoryID])
		}
	}
	a.vodMu.RLock()
	defer a.vodMu.RUnlock()
	if cat := a.visibleCatalogLocked(); cat != nil {
		if item, ok := cat.MovieByID[id]; ok {
			return animeVOD(item.Name, item.Genre, categories[item.CategoryID])
		}
	}
	return false
}

func (a *app) animeSeriesIDHidden(id string) bool {
	return a.animeSeriesIDHiddenFor(id, a.hideAnimeVOD())
}

func (a *app) animeSeriesIDHiddenFor(id string, hide bool) bool {
	if !hide || id == "" {
		return false
	}
	categories := a.vodCategoryNames(false)
	if extra := a.uspehSource().snapshot().vod; extra != nil {
		if show, ok := extra.shows[id]; ok {
			return animeVOD(show.info.Name, show.info.Genre, categories[show.info.CategoryID])
		}
	}
	if extra := a.kinoSource().snapshot().vod; extra != nil {
		if item, ok := extra.shows[id]; ok {
			return animeVOD(item.Name, item.Genre, categories[item.CategoryID])
		}
	}
	a.vodMu.RLock()
	defer a.vodMu.RUnlock()
	if cat := a.visibleCatalogLocked(); cat != nil {
		if item, ok := cat.SeriesByID[id]; ok {
			return animeVOD(item.Name, item.Genre, categories[item.CategoryID])
		}
	}
	return false
}

func (a *app) animeEpisodeHidden(id string) bool {
	return a.animeEpisodeHiddenFor(id, a.hideAnimeVOD())
}

func (a *app) animeEpisodeHiddenFor(id string, hide bool) bool {
	if !hide || id == "" {
		return false
	}
	if len(id) > 5 {
		if a.animeSeriesIDHiddenFor(id[:len(id)-5], true) {
			return true
		}
	}
	a.vodMu.RLock()
	seriesID := ""
	if cat := a.visibleCatalogLocked(); cat != nil {
		if ep, ok := cat.EpisodeByID[id]; ok {
			seriesID = ep.SeriesID
		}
	}
	a.vodMu.RUnlock()
	return seriesID != "" && a.animeSeriesIDHiddenFor(seriesID, true)
}
