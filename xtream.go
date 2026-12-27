package main

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (a *app) xtreamAuth(user, pass string) bool {
	return a.xtreamAuthRole(user, pass) != xtreamRoleNone
}

func (a *app) handlePlayerAPI(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := firstNonEmpty(r.Form.Get("username"), r.URL.Query().Get("username"))
	pass := firstNonEmpty(r.Form.Get("password"), r.URL.Query().Get("password"))
	action := firstNonEmpty(r.Form.Get("action"), r.URL.Query().Get("action"))
	role := a.xtreamAuthRole(user, pass)
	if role == xtreamRoleNone {
		writeJSON(w, http.StatusOK, map[string]any{
			"user_info": map[string]any{"auth": 0, "status": "Disabled"},
		})
		return
	}

	switch action {
	case "", "get_account_info":
		writeJSON(w, http.StatusOK, a.accountInfo(r, user, pass))
	case "get_live_categories":
		if role == xtreamRoleKids {
			writeJSON(w, http.StatusOK, a.kidsLiveCategories())
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamLiveCategories())
	case "get_live_streams":
		if role == xtreamRoleKids {
			writeJSON(w, http.StatusOK, a.kidsLiveStreams(r, r.Form.Get("category_id")))
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamLiveStreams(r, r.Form.Get("category_id")))
	case "get_vod_categories":
		if role == xtreamRoleKids {
			writeJSON(w, http.StatusOK, a.kidsCategories(true))
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamCategories(true))
	case "get_series_categories":
		if role == xtreamRoleKids {
			writeJSON(w, http.StatusOK, a.kidsCategories(false))
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamCategories(false))
	case "get_vod_streams":
		if role == xtreamRoleKids {
			writeJSON(w, http.StatusOK, a.kidsMovies(r.Form.Get("category_id")))
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamMovies(r.Form.Get("category_id")))
	case "get_series":
		if role == xtreamRoleKids {
			writeJSON(w, http.StatusOK, a.kidsSeries(r.Form.Get("category_id")))
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamSeries(r.Form.Get("category_id")))
	case "get_vod_info":
		id := firstNonEmpty(r.Form.Get("vod_id"), r.URL.Query().Get("vod_id"))
		if a.animeMovieIDHiddenFor(id, a.hideAnimeForRole(role)) {
			writeJSON(w, http.StatusOK, map[string]any{})
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamVODInfo(id))
	case "get_series_info":
		id := firstNonEmpty(r.Form.Get("series_id"), r.URL.Query().Get("series_id"))
		if a.animeSeriesIDHiddenFor(id, a.hideAnimeForRole(role)) {
			writeJSON(w, http.StatusOK, map[string]any{"seasons": []any{}, "info": map[string]any{}, "episodes": map[string]any{}})
			return
		}
		if v := a.uspehSource().snapshot().vod; v != nil {
			if show, ok := v.shows[id]; ok {
				writeJSON(w, http.StatusOK, a.xtreamSeriesInfo(show.details()))
				return
			}
		}
		if k := a.kinoSource(); k != nil {
			if details, err := k.seriesDetails(id); err == nil {
				writeJSON(w, http.StatusOK, a.xtreamSeriesInfo(details))
				return
			}
		}
		details, err := a.seriesDetails(r.Context(), id)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"seasons": []any{}, "info": map[string]any{}, "episodes": map[string]any{}})
			return
		}
		writeJSON(w, http.StatusOK, a.xtreamSeriesInfo(details))
	case "get_short_epg", "get_simple_data_table":
		writeJSON(w, http.StatusOK, map[string]any{"epg_listings": []any{}})
	default:
		writeJSON(w, http.StatusOK, []any{})
	}
}

func (a *app) accountInfo(r *http.Request, user, pass string) map[string]any {
	base := a.publicBase(r)
	host, port := hostPort(base, r)
	now := time.Now()
	return map[string]any{
		"user_info": map[string]any{
			"username":               user,
			"password":               pass,
			"message":                "",
			"auth":                   1,
			"status":                 "Active",
			"exp_date":               "1999999999",
			"is_trial":               "0",
			"active_cons":            "0",
			"created_at":             strconv.FormatInt(now.Add(-24*time.Hour).Unix(), 10),
			"max_connections":        "1",
			"allowed_output_formats": []string{"m3u8", "ts"},
		},
		"server_info": map[string]any{
			"url":             host,
			"port":            port,
			"https_port":      "443",
			"server_protocol": protocolOf(base),
			"rtmp_port":       "0",
			"timezone":        "Europe/Moscow",
			"timestamp_now":   now.Unix(),
			"time_now":        now.Format("2006-01-02 15:04:05"),
		},
	}
}

func (a *app) xtreamCategories(vod bool) []map[string]any {
	extra := a.uspehSource().snapshot().vod
	kino := a.kinoSource().snapshot().vod
	a.vodMu.RLock()
	defer a.vodMu.RUnlock()
	var src []category
	if cat := a.visibleCatalogLocked(); cat != nil {
		if vod {
			src = cat.vodCategories()
		} else {
			src = cat.SeriesCategories
		}
	}
	if extra != nil {
		kind := ""
		if vod && len(extra.movies) > 0 {
			kind = "movie"
		} else if !vod && len(extra.series) > 0 {
			kind = "series"
		}
		if kind != "" {
			src = append(src[:len(src):len(src)], category{ID: uspehID("category", kind), Name: uspehName})
		}
	}
	if kino != nil {
		if vod {
			src = append(src[:len(src):len(src)], kino.movieCats...)
		} else {
			src = append(src[:len(src):len(src)], kino.seriesCats...)
		}
	}
	out := make([]map[string]any, 0, len(src))
	for _, cat := range src {
		if a.hideAnimeVOD() && isAnimeText(cat.Name) {
			continue
		}
		out = append(out, map[string]any{
			"category_id":   cat.ID,
			"category_name": cat.Name,
			"parent_id":     0,
		})
	}
	return out
}

func (a *app) xtreamMovies(categoryID string) []map[string]any {
	extra := a.uspehSource().snapshot().vod
	kino := a.kinoSource().snapshot().vod
	categories := a.vodCategoryNames(true)
	a.vodMu.RLock()
	defer a.vodMu.RUnlock()
	movies := a.visibleCatalogLocked().vodMovies()
	if extra != nil {
		movies = append(movies[:len(movies):len(movies)], extra.movies...)
	}
	if kino != nil {
		movies = append(movies[:len(movies):len(movies)], kino.freshMovies...)
		movies = append(movies, kino.popMovies...)
		movies = append(movies, kino.movies...)
	}
	out := make([]map[string]any, 0, len(movies))
	seen := make(map[string]bool, len(movies))
	num := 1
	for _, item := range movies {
		if categoryID != "" && item.CategoryID != categoryID {
			continue
		}
		if seen[item.ID] {
			continue
		}
		if a.animeMovieHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		row := map[string]any{
			"num":                 num,
			"name":                item.Name,
			"stream_type":         "movie",
			"stream_id":           atoiDefault(item.ID),
			"stream_icon":         betterPosterURL(item.Icon),
			"rating":              item.Rating,
			"rating_5based":       0,
			"added":               item.Added,
			"category_id":         item.CategoryID,
			"container_extension": "m3u8",
			"custom_sid":          "",
			"direct_source":       "",
		}
		attachTMDBFields(row, a.tmdbIDFor(false, item.ID))
		out = append(out, row)
		num++
	}
	return out
}

func (a *app) xtreamSeries(categoryID string) []map[string]any {
	var items []series
	var categories map[string]map[string]bool
	a.vodMu.RLock()
	if cat := a.visibleCatalogLocked(); cat != nil {
		items = append(items, cat.Grouped...)
		categories = cat.GroupCategories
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
	out := make([]map[string]any, 0, len(items))
	seen := make(map[string]bool, len(items))
	categoryNames := a.vodCategoryNames(false)
	num := 1
	for _, item := range items {
		if categoryID != "" && item.CategoryID != categoryID && !categories[item.ID][categoryID] {
			continue
		}
		if seen[item.ID] {
			continue
		}
		if a.animeSeriesHidden(item, categoryNames) {
			continue
		}
		seen[item.ID] = true
		row := map[string]any{
			"num":              num,
			"name":             item.Name,
			"series_id":        atoiDefault(item.ID),
			"cover":            a.playerImageURL(betterPosterURL(item.Cover)),
			"plot":             item.Plot,
			"cast":             item.Cast,
			"director":         item.Director,
			"genre":            item.Genre,
			"releaseDate":      item.Year,
			"last_modified":    item.Added,
			"rating":           item.Rating,
			"rating_5based":    0,
			"backdrop_path":    []string{},
			"youtube_trailer":  item.Trailer,
			"episode_run_time": "",
			"category_id":      item.CategoryID,
		}
		attachTMDBFields(row, a.tmdbIDFor(true, item.ID))
		out = append(out, row)
		num++
	}
	return out
}

func (a *app) xtreamVODInfo(id string) map[string]any {
	var item movie
	var ok bool
	if v := a.uspehSource().snapshot().vod; v != nil {
		item, ok = v.byID[id]
	}
	if !ok {
		if v := a.kinoSource().snapshot().vod; v != nil {
			item, ok = v.byID[id]
		}
	}
	if !ok {
		a.vodMu.RLock()
		if cat := a.visibleCatalogLocked(); cat != nil {
			item, ok = cat.MovieByID[id]
		}
		a.vodMu.RUnlock()
	}
	if !ok {
		return map[string]any{}
	}
	info := map[string]any{
		"movie_image":     betterPosterURL(item.Icon),
		"backdrop_path":   []string{},
		"youtube_trailer": "",
		"genre":           "",
		"plot":            item.Plot,
		"cast":            "",
		"rating":          item.Rating,
		"director":        "",
		"releasedate":     item.Year,
		"duration_secs":   item.DurationSec,
		"duration":        item.Duration,
	}
	attachTMDBFields(info, a.tmdbIDFor(false, item.ID))
	return map[string]any{
		"info": info,
		"movie_data": map[string]any{
			"stream_id":           atoiDefault(item.ID),
			"name":                item.Name,
			"added":               item.Added,
			"category_id":         item.CategoryID,
			"container_extension": "m3u8",
		},
	}
}

func (a *app) xtreamSeriesInfo(details seriesDetails) map[string]any {
	seasons := map[int]int{}
	episodes := map[string][]map[string]any{}
	for _, ep := range details.Episodes {
		seasons[ep.Season]++
		key := strconv.Itoa(ep.Season)
		image := episodeImage(ep, details.Info.Cover)
		episodes[key] = append(episodes[key], map[string]any{
			"id":                  ep.ID,
			"episode_num":         ep.EpisodeNum,
			"title":               ep.Title,
			"container_extension": "m3u8",
			"info": map[string]any{
				"movie_image":   image,
				"cover_big":     image,
				"plot":          ep.Plot,
				"releasedate":   details.Info.Year,
				"rating":        "",
				"duration_secs": ep.DurationSec,
				"duration":      ep.Duration,
			},
			"custom_sid":    "",
			"added":         details.Info.Added,
			"season":        ep.Season,
			"direct_source": "",
		})
	}
	seasonList := make([]map[string]any, 0, len(seasons))
	for season, count := range seasons {
		seasonList = append(seasonList, map[string]any{
			"air_date":      "",
			"episode_count": count,
			"id":            season,
			"name":          fmt.Sprintf("Сезон %d", season),
			"overview":      "",
			"season_number": season,
			"cover":         a.playerImageURL(betterPosterURL(details.Info.Cover)),
			"cover_big":     a.playerImageURL(betterPosterURL(details.Info.Cover)),
		})
	}
	info := map[string]any{
		"name":             details.Info.Name,
		"cover":            a.playerImageURL(betterPosterURL(details.Info.Cover)),
		"plot":             details.Info.Plot,
		"cast":             details.Info.Cast,
		"director":         details.Info.Director,
		"genre":            details.Info.Genre,
		"releaseDate":      details.Info.Year,
		"last_modified":    details.Info.Added,
		"rating":           details.Info.Rating,
		"rating_5based":    0,
		"backdrop_path":    seriesBackdrop(details.Info),
		"youtube_trailer":  details.Info.Trailer,
		"episode_run_time": "",
		"category_id":      details.Info.CategoryID,
	}
	attachTMDBFields(info, a.tmdbIDFor(true, details.Info.ID))
	return map[string]any{
		"seasons":  seasonList,
		"info":     info,
		"episodes": episodes,
	}
}

func (a *app) handlePlayback(w http.ResponseWriter, r *http.Request) {
	kind, user, pass, id, ok := parsePlaybackPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	role := a.xtreamAuthRole(user, pass)
	if role == xtreamRoleNone {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	hideAnime := a.hideAnimeForRole(role)
	if kind == "movie" && a.animeMovieIDHiddenFor(id, hideAnime) {
		http.NotFound(w, r)
		return
	}
	if kind == "series" && a.animeEpisodeHiddenFor(id, hideAnime) {
		http.NotFound(w, r)
		return
	}
	if isUspehPlayback(kind, id) {
		u := a.uspehSource()
		if u == nil {
			http.NotFound(w, r)
			return
		}
		u.play(w, r, kind, id)
		return
	}
	if isKinoPlayback(kind, id) {
		k := a.kinoSource()
		if k == nil {
			http.NotFound(w, r)
			return
		}
		k.play(w, r, kind, id)
		return
	}
	if kind != "live" && a.currentConfig().PortalDisabled {
		http.NotFound(w, r)
		return
	}

	fid := id
	fallback := ""
	switch kind {
	case "movie":
		a.vodMu.RLock()
		if a.cat != nil {
			if item, found := a.cat.MovieByID[id]; found {
				fid = item.FID
				fallback = item.FallbackURL
			}
		}
		a.vodMu.RUnlock()
	case "series":
		a.vodMu.RLock()
		found := false
		if a.cat != nil {
			if ep, ok := a.cat.EpisodeByID[id]; ok {
				fid = ep.FID
				fallback = ep.FallbackURL
				found = true
			}
		}
		a.vodMu.RUnlock()
		if !found {
			// Episode lists are loaded lazily; resolve by portal fid directly.
			fid = id
		}
	case "live":
		if stream := a.liveStreamURL(id); stream != "" {
			http.Redirect(w, r, stream, http.StatusFound)
			return
		}
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}

	client, err := a.portal()
	if err != nil {
		http.Error(w, "portal is not configured", http.StatusBadGateway)
		return
	}
	stream, _, err := client.resolve(r.Context(), fid)
	if err != nil || !validStreamURL(stream) {
		if validStreamURL(fallback) && !strings.Contains(fallback, client.link.Key) {
			stream = fallback
		} else {
			http.Error(w, "stream unavailable", http.StatusBadGateway)
			return
		}
	}
	http.Redirect(w, r, stream, http.StatusFound)
}

func parsePlaybackPath(path string) (kind, user, pass, id string, ok bool) {
	path = strings.TrimPrefix(path, "/")
	parts := strings.Split(path, "/")
	if len(parts) != 4 {
		return "", "", "", "", false
	}
	kind = parts[0]
	if kind != "movie" && kind != "series" && kind != "live" && kind != "uspeh" && kind != "kinopub" {
		return "", "", "", "", false
	}
	user, _ = url.PathUnescape(parts[1])
	pass, _ = url.PathUnescape(parts[2])
	file := parts[3]
	if dot := strings.LastIndex(file, "."); dot > 0 {
		file = file[:dot]
	}
	if file == "" {
		return "", "", "", "", false
	}
	return kind, user, pass, file, true
}

func hostPort(base string, r *http.Request) (string, string) {
	parsed, err := url.Parse(base)
	if err != nil {
		return r.Host, "8080"
	}
	host := parsed.Hostname()
	port := parsed.Port()
	if port == "" {
		if parsed.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	if host == "" {
		host, port, _ = net.SplitHostPort(r.Host)
	}
	return host, port
}

func protocolOf(base string) string {
	if strings.HasPrefix(base, "https://") {
		return "https"
	}
	return "http"
}

func atoiDefault(value string) int {
	n, _ := strconv.Atoi(value)
	return n
}

func episodeImage(ep episode, seriesCover string) string {
	icon := strings.TrimSpace(ep.Icon)
	cover := betterPosterURL(seriesCover)
	if icon == "" || icon == seriesCover || icon == cover || isPortalPoster(icon) {
		return ""
	}
	return icon
}

func seriesBackdrop(info series) []string {
	if strings.TrimSpace(info.Backdrop) != "" {
		return []string{info.Backdrop}
	}
	return []string{}
}
