package main

import (
	"context"
	"log"
	"time"
)

func (a *app) startVOD() {
	a.loadLocalSettings()
	a.loadCatalog()
	a.loadTMDBCache()
	a.loadOMDbCache()
	a.loadKinopoiskCache()
	a.loadPosterCache()
	if a.currentConfig().PortalLink != "" {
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
		if a.currentConfig().PortalLink == "" {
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
	return map[string]any{
		"ready":          st.Ready,
		"updating":       st.Updating,
		"stage":          st.Stage,
		"detail":         st.Detail,
		"percent":        st.Percent,
		"error":          st.Error,
		"movies":         st.Movies,
		"series":         st.Series,
		"categories":     st.Categories,
		"portalReady":    cfg.PortalLink != "",
		"tmdbReady":      cfg.TMDBAPIKey != "",
		"imdbReady":      cfg.IMDbAPIKey != "",
		"kinopoiskReady": cfg.KinopoiskAPIKey != "",
		"xtreamUsername": cfg.XtreamUsername,
		"xtreamPassword": cfg.XtreamPassword,
	}
}
