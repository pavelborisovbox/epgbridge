package main

import (
	"context"
	"log"
	"time"
)

func (cfg config) portalActive() bool {
	return !cfg.PortalDisabled && cfg.PortalLink != ""
}

// Keep the cached catalog intact while excluding it from player requests.
// Caller holds vodMu for the duration of the read.
func (a *app) visibleCatalogLocked() *catalog {
	if a.currentConfig().PortalDisabled {
		return nil
	}
	return a.cat
}

func (a *app) startVOD() {
	a.loadLocalSettings()
	a.loadCatalog()
	a.loadPosterCache()
	a.cfgMu.Lock()
	a.configureUspehLocked()
	a.configureKinoLocked()
	a.cfgMu.Unlock()
	if a.currentConfig().portalActive() {
		go func() {
			if err := a.refreshCatalog(context.Background()); err != nil {
				log.Printf("startup catalog: %s", a.safeErr(err))
			}
		}()
	}
	go a.catalogLoop()
}

func (a *app) catalogLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		if !a.currentConfig().portalActive() {
			continue
		}
		a.vodMu.RLock()
		due := a.vod.NextAt.IsZero() || time.Now().After(a.vod.NextAt)
		updating := a.vod.Updating
		a.vodMu.RUnlock()
		if !due || updating {
			continue
		}
		if err := a.refreshCatalog(context.Background()); err != nil {
			log.Printf("catalog refresh: %s", a.safeErr(err))
		}
	}
}

func (a *app) vodStatusView() map[string]any {
	a.vodMu.RLock()
	st := a.vod
	a.vodMu.RUnlock()
	cfg := a.currentConfig()
	if cfg.PortalDisabled {
		st = catalogStatus{}
	}
	movies, shows, updating, uspeh := a.uspehSource().status()
	kinoMovies, kinoShows, kinoUpdating, kino := a.kinoSource().status()
	if movies > 0 {
		st.Categories++
	}
	if shows > 0 {
		st.Categories++
	}
	st.Categories += a.kinoSource().categoryCount()
	return map[string]any{
		"uspeh":          uspeh,
		"uspehEnabled":   !cfg.UspehDisabled,
		"kinopub":        kino,
		"kinopubEnabled": !cfg.KinoDisabled,
		"updatedAt":      formatTime(st.UpdatedAt),
		"nextAt":         formatTime(st.NextAt),
		"ready":          st.Ready || movies+shows+kinoMovies+kinoShows > 0,
		"updating":       st.Updating || updating || kinoUpdating,
		"portalUpdating": st.Updating,
		"stage":          st.Stage,
		"detail":         st.Detail,
		"percent":        st.Percent,
		"error":          st.Error,
		"movies":         st.Movies + movies + kinoMovies,
		"series":         st.Series + shows + kinoShows,
		"categories":     st.Categories,
		"portalReady":    cfg.portalActive(),
		"imdbReady":      cfg.IMDbAPIKey != "",
		"kinopoiskReady": cfg.KinopoiskAPIKey != "",
		"tmdb":           a.tmdbIDs.view(),
		"xtreamUsername": cfg.XtreamUsername,
		"xtreamPassword": cfg.XtreamPassword,
		"kidsEnabled":    cfg.KidsEnabled,
		"kidsUsername":   firstNonEmpty(cfg.KidsUsername, "kids"),
		"kidsPassword":   firstNonEmpty(cfg.KidsPassword, cfg.XtreamPassword),
		"kidsMovies":     a.kidsMovieCount(),
		"kidsSeries":     a.kidsSeriesCount(),
		"kidsChannels":   a.kidsChannelCount(),
		"hideAnime":      cfg.HideAnime,
		"kidsHideAnime":  cfg.HideAnimeKids,
		"xtreamMovies":   a.xtreamMovieCount(),
		"xtreamSeries":   a.xtreamSeriesCount(),
	}
}
