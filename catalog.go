package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type catalog struct {
	UpdatedAt        time.Time                  `json:"updatedAt"`
	VODCategories    []category                 `json:"vodCategories"`
	SeriesCategories []category                 `json:"seriesCategories"`
	Movies           []movie                    `json:"movies"`
	Series           []series                   `json:"series"`
	MovieByID        map[string]movie           `json:"-"`
	SeriesByID       map[string]series          `json:"-"`
	EpisodeByID      map[string]episode         `json:"-"`
	SeriesInfo       map[string]seriesDetails   `json:"seriesInfo"`
	Grouped          []series                   `json:"-"`
	GroupOf          map[string]string          `json:"-"`
	SeriesParts      map[string][]series        `json:"-"`
	GroupCategories  map[string]map[string]bool `json:"-"`
	TVMovies         []movie                    `json:"-"`
	VOD              []movie                    `json:"-"`
	VODCats          []category                 `json:"-"`
}

type category struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	FID  string `json:"fid"`
}

type movie struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	CategoryID  string `json:"categoryId"`
	Icon        string `json:"icon"`
	Plot        string `json:"plot"`
	Year        string `json:"year"`
	Duration    string `json:"duration"`
	DurationSec int    `json:"durationSec"`
	Rating      string `json:"rating"`
	Added       string `json:"added"`
	Genre       string `json:"genre,omitempty"`
	Country     string `json:"country,omitempty"`
	Subtype     string `json:"subtype,omitempty"`
	KinopoiskID string `json:"kinopoiskId,omitempty"`
	IMDbID      string `json:"imdbId,omitempty"`
	FID         string `json:"fid"`
	FallbackURL string `json:"fallbackUrl,omitempty"`
}

type series struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	CategoryID   string `json:"categoryId"`
	Cover        string `json:"cover"`
	Backdrop     string `json:"backdrop,omitempty"`
	Plot         string `json:"plot"`
	Year         string `json:"year"`
	Added        string `json:"added,omitempty"`
	FID          string `json:"fid"`
	Cast         string `json:"cast,omitempty"`
	Director     string `json:"director,omitempty"`
	Genre        string `json:"genre,omitempty"`
	Country      string `json:"country,omitempty"`
	Subtype      string `json:"subtype,omitempty"`
	KinopoiskID  string `json:"kinopoiskId,omitempty"`
	IMDbID       string `json:"imdbId,omitempty"`
	Trailer      string `json:"trailer,omitempty"`
	Rating       string `json:"rating,omitempty"`
	Duration     string `json:"duration,omitempty"`
	DurationSec  int    `json:"durationSec,omitempty"`
	TV           bool   `json:"tv,omitempty"`
	LookupSeason int    `json:"-"`
}

type episode struct {
	ID          string `json:"id"`
	SeriesID    string `json:"seriesId"`
	Season      int    `json:"season"`
	EpisodeNum  int    `json:"episodeNum"`
	Title       string `json:"title"`
	FID         string `json:"fid"`
	FallbackURL string `json:"fallbackUrl,omitempty"`
	Duration    string `json:"duration"`
	DurationSec int    `json:"durationSec"`
	Plot        string `json:"plot"`
	Icon        string `json:"icon"`
}

type seriesDetails struct {
	Info     series    `json:"info"`
	Episodes []episode `json:"episodes"`
}

type catalogStatus struct {
	Ready      bool      `json:"ready"`
	Updating   bool      `json:"updating"`
	Stage      string    `json:"stage,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	Percent    int       `json:"percent"`
	Error      string    `json:"error,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt,omitempty"`
	NextAt     time.Time `json:"nextAt,omitempty"`
	Movies     int       `json:"movies"`
	Series     int       `json:"series"`
	Categories int       `json:"categories"`
}

var (
	seasonEpisodeRE = regexp.MustCompile(`(?i)(?:s|сезон\s*)(\d{1,2})\s*(?:e|x|сери[яие]\s*|эпизод\s*)(\d{1,3})`)
	episodeOnlyRE   = regexp.MustCompile(`(?i)(?:сери[яие]|эпизод|episode)\s*(\d{1,3})`)
	seasonOnlyRE    = regexp.MustCompile(`(?i)(?:сезон|season)\s*(\d{1,2})`)
)

func newCatalog() *catalog {
	return &catalog{
		MovieByID:   map[string]movie{},
		SeriesByID:  map[string]series{},
		EpisodeByID: map[string]episode{},
		SeriesInfo:  map[string]seriesDetails{},
	}
}

func (c *catalog) index() {
	c.stampAddedFromFID()
	c.MovieByID = make(map[string]movie, len(c.Movies))
	c.SeriesByID = make(map[string]series, len(c.Series))
	c.EpisodeByID = map[string]episode{}
	if c.SeriesInfo == nil {
		c.SeriesInfo = map[string]seriesDetails{}
	}
	for _, item := range c.Movies {
		c.MovieByID[item.ID] = item
	}
	grouped := groupSeries(c.Series)
	c.Grouped = grouped.Series
	c.SeriesByID = grouped.ByID
	c.GroupOf = grouped.GroupOf
	c.SeriesParts = grouped.Parts
	c.GroupCategories = grouped.Categories
	c.promoteTVSingles()
	for _, item := range c.TVMovies {
		c.MovieByID[item.ID] = item
	}
	for _, details := range c.SeriesInfo {
		for _, ep := range details.Episodes {
			c.EpisodeByID[ep.ID] = ep
		}
	}
}

func (c *catalog) vodMovies() []movie {
	if c == nil {
		return nil
	}
	if len(c.VOD) > 0 {
		return c.VOD
	}
	return c.Movies
}

func (c *catalog) vodCategories() []category {
	if c == nil {
		return nil
	}
	if len(c.VODCats) > 0 {
		return c.VODCats
	}
	return c.VODCategories
}

func movieFromTV(item series) movie {
	return movie{
		ID:          item.ID,
		Name:        item.Name,
		CategoryID:  item.CategoryID,
		Icon:        item.Cover,
		Plot:        item.Plot,
		Year:        item.Year,
		Duration:    item.Duration,
		DurationSec: item.DurationSec,
		Added:       item.Added,
		FID:         firstNonEmpty(item.FID, item.ID),
	}
}

func (c *catalog) promoteTVSingles() {
	c.TVMovies = nil
	c.VOD = append([]movie(nil), c.Movies...)
	c.VODCats = append([]category(nil), c.VODCategories...)
	if c.SeriesParts == nil {
		return
	}
	keep := make([]series, 0, len(c.Grouped))
	tvCat := category{}
	for _, cat := range c.SeriesCategories {
		if isTVCategory(cat.Name) {
			tvCat = cat
			break
		}
	}
	for _, item := range c.Grouped {
		parts := c.SeriesParts[item.ID]
		if item.TV && len(parts) <= 1 {
			src := item
			if len(parts) == 1 {
				src = parts[0]
				src.Added = item.Added
			}
			card := movieFromTV(src)
			if card.CategoryID == "" {
				card.CategoryID = tvCat.ID
			}
			c.TVMovies = append(c.TVMovies, card)
			delete(c.SeriesByID, item.ID)
			delete(c.SeriesParts, item.ID)
			delete(c.GroupCategories, item.ID)
			for _, member := range parts {
				delete(c.GroupOf, member.ID)
			}
			delete(c.GroupOf, item.ID)
			continue
		}
		keep = append(keep, item)
	}
	c.Grouped = keep
	c.VOD = append(c.VOD, c.TVMovies...)
	if len(c.TVMovies) > 0 && tvCat.ID != "" {
		found := false
		for _, cat := range c.VODCats {
			if cat.ID == tvCat.ID {
				found = true
				break
			}
		}
		if !found {
			c.VODCats = append(c.VODCats, tvCat)
		}
	}
}

func (a *app) catalogPath() string { return filepath.Join(a.cfg.DataDir, "catalog.json") }

func (a *app) loadCatalog() {
	data, err := os.ReadFile(a.catalogPath())
	if err != nil {
		return
	}
	var cat catalog
	if json.Unmarshal(data, &cat) != nil {
		return
	}
	stripped := cat.stripSecretURLs(a.portalKey())
	dated := cat.stampAddedFromFID()
	cat.index()
	a.vodMu.Lock()
	a.cat = &cat
	a.vod.Ready = len(cat.Movies) > 0 || len(cat.Series) > 0
	a.vod.UpdatedAt = cat.UpdatedAt
	if !cat.UpdatedAt.IsZero() {
		every := a.cfg.CatalogRefreshEvery
		if every <= 0 {
			every = 12 * time.Hour
		}
		a.vod.NextAt = cat.UpdatedAt.Add(every)
	}
	a.vod.Movies = len(cat.vodMovies())
	a.vod.Series = len(cat.Grouped)
	a.vod.Categories = len(cat.vodCategories()) + len(cat.SeriesCategories)
	a.vodMu.Unlock()
	if stripped || dated {
		_ = a.saveCatalog(&cat)
	}
}

func (a *app) saveCatalog(cat *catalog) error {
	cat.stripSecretURLs(a.portalKey())
	raw, err := json.Marshal(cat)
	if err != nil {
		return err
	}
	tmp := a.catalogPath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.catalogPath())
}

func (a *app) refreshCatalog(ctx context.Context) error {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()

	a.cfgMu.Lock()
	if !a.cfg.portalActive() {
		a.cfgMu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	a.cancelPortalRefresh = cancel
	a.cfgMu.Unlock()
	defer func() {
		cancel()
		a.cfgMu.Lock()
		a.cancelPortalRefresh = nil
		a.cfgMu.Unlock()
	}()

	err := a.fetchCatalog(ctx)
	if ctx.Err() != nil {
		a.setStatus(func(st *catalogStatus) {
			st.Updating = false
			st.Stage, st.Detail, st.Error = "", "", ""
		})
		return nil
	}
	return err
}

func (a *app) fetchCatalog(ctx context.Context) error {
	a.setStatus(func(st *catalogStatus) {
		st.Updating = true
		st.Stage = "connect"
		st.Detail = "Читаю разделы портала"
		st.Percent = 2
		st.Error = ""
	})

	client, err := a.portal()
	if err != nil {
		a.failRefresh(err)
		return err
	}

	root, _, err := client.listAll(ctx, map[string]any{"limit": 300})
	if err != nil {
		a.failRefresh(err)
		return err
	}

	next := newCatalog()
	next.UpdatedAt = time.Now()
	movieSeen := map[string]bool{}
	seriesSeen := map[string]bool{}

	for i, item := range root {
		if item.Type != "category" {
			continue
		}
		if skipCategory(item.Title) {
			continue
		}
		fid := itemFID(item)
		if fid == "" {
			continue
		}
		a.setStatus(func(st *catalogStatus) {
			st.Stage = "catalog"
			st.Detail = item.Title
			st.Percent = 5 + (i * 90 / max(1, len(root)))
		})
		req := copyParams(item.Request)
		if req["cmd"] == nil {
			req["cmd"] = "flicks"
			req["fid"] = fid
		}
		req["limit"] = 300
		req["offset"] = 0
		items, _, err := client.listAll(ctx, req)
		if err != nil {
			a.failRefresh(fmt.Errorf("не удалось прочитать раздел"))
			return err
		}
		kind := classifyItems(item.Title, items)
		cat := category{ID: fid, Name: item.Title, FID: fid}
		switch kind {
		case "series":
			next.SeriesCategories = append(next.SeriesCategories, cat)
			tv := isTVCategory(item.Title)
			for _, row := range items {
				if tv {
					if row.Type != "stream" {
						continue
					}
				} else if row.Type != "multistream" && row.Type != "category" {
					continue
				}
				id := itemFID(row)
				if id == "" || seriesSeen[id] {
					continue
				}
				seriesSeen[id] = true
				card := series{
					ID:         id,
					Name:       strings.TrimSpace(row.Title),
					CategoryID: fid,
					Cover:      artworkURL(client.link.URL, row.Img, row.ImgLR),
					Plot:       strings.TrimSpace(row.Description),
					Year:       row.Year.String(),
					FID:        id,
					TV:         tv,
				}
				if tv {
					card.Duration = row.Duration.String()
					card.DurationSec = parseDuration(row.Duration.String())
				}
				next.Series = append(next.Series, card)
			}
		default:
			next.VODCategories = append(next.VODCategories, cat)
			for _, row := range items {
				if row.Type != "stream" {
					continue
				}
				id := itemFID(row)
				if id == "" || movieSeen[id] {
					continue
				}
				movieSeen[id] = true
				next.Movies = append(next.Movies, movieFromItem(client.link.URL, fid, row))
			}
		}
	}

	a.vodMu.RLock()
	if a.cat != nil && a.cat.SeriesInfo != nil {
		next.SeriesInfo = a.cat.SeriesInfo
	}
	a.vodMu.RUnlock()
	next.index()

	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.saveCatalog(next); err != nil {
		a.failRefresh(err)
		return err
	}

	a.vodMu.Lock()
	a.cat = next
	a.vod.Ready = true
	a.vod.Updating = false
	a.vod.Stage = ""
	a.vod.Detail = ""
	a.vod.Percent = 100
	a.vod.Error = ""
	a.vod.UpdatedAt = next.UpdatedAt
	a.vod.NextAt = time.Now().Add(a.cfg.CatalogRefreshEvery)
	a.vod.Movies = len(next.vodMovies())
	a.vod.Series = len(next.Grouped)
	a.vod.Categories = len(next.vodCategories()) + len(next.SeriesCategories)
	a.vodMu.Unlock()
	return nil
}

func (a *app) failRefresh(err error) {
	a.vodMu.Lock()
	a.vod.Updating = false
	a.vod.Stage = ""
	a.vod.Error = safeError(err)
	a.vod.NextAt = time.Now().Add(a.cfg.CatalogRefreshEvery)
	a.vodMu.Unlock()
}

func (a *app) seriesDetails(ctx context.Context, seriesID string) (seriesDetails, error) {
	a.vodMu.RLock()
	cat := a.visibleCatalogLocked()
	if cat == nil {
		a.vodMu.RUnlock()
		return seriesDetails{}, fmt.Errorf("series not found")
	}
	groupID := seriesID
	if mapped := cat.GroupOf[seriesID]; mapped != "" {
		groupID = mapped
	}
	info, ok := cat.SeriesByID[groupID]
	parts := append([]series(nil), cat.SeriesParts[groupID]...)
	a.vodMu.RUnlock()
	if !ok {
		return seriesDetails{}, fmt.Errorf("series not found")
	}
	if len(parts) == 0 {
		parts = []series{info}
	}
	if info.TV {
		return tvSeriesDetails(info, parts), nil
	}

	details := seriesDetails{Info: info}
	var firstErr error
	for _, part := range parts {
		source, err := a.sourceSeriesDetails(ctx, part)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		source = remapSeriesEpisodes(source, part, groupID)
		details.Episodes = append(details.Episodes, source.Episodes...)
	}
	if len(details.Episodes) == 0 {
		if firstErr != nil {
			return seriesDetails{}, firstErr
		}
		return details, nil
	}
	sortSeriesEpisodes(details.Episodes)
	return details, nil
}

func (a *app) sourceSeriesDetails(ctx context.Context, info series) (seriesDetails, error) {
	a.vodMu.RLock()
	if a.cat != nil {
		if details, ok := a.cat.SeriesInfo[info.ID]; ok && len(details.Episodes) > 0 {
			a.vodMu.RUnlock()
			return a.ensureEpisodeArtwork(info.ID, details), nil
		}
	}
	a.vodMu.RUnlock()

	client, err := a.portal()
	if err != nil {
		return seriesDetails{}, err
	}
	items, _, err := client.listAll(ctx, map[string]any{"cmd": "flick", "fid": asInt(info.FID)})
	if err != nil {
		id, convErr := strconv.Atoi(info.FID)
		if convErr != nil {
			return seriesDetails{}, err
		}
		items, _, err = client.listAll(ctx, map[string]any{"cmd": "flick", "fid": id})
		if err != nil {
			return seriesDetails{}, err
		}
	}

	details := seriesDetails{Info: info}
	seasonHint := 1
	epNum := 0
	for _, item := range items {
		if item.Type == "category" || item.Type == "multistream" {
			if n := parseSeason(item.Title); n > 0 {
				seasonHint = n
			}
			nested, _, nestErr := client.listAll(ctx, item.Request)
			if nestErr != nil {
				continue
			}
			for _, child := range nested {
				if child.Type != "stream" {
					continue
				}
				epNum++
				details.Episodes = append(details.Episodes, episodeFromItem(client.link.URL, info.ID, seasonHint, epNum, child, info.Cover))
			}
			continue
		}
		if item.Type != "stream" {
			continue
		}
		epNum++
		details.Episodes = append(details.Episodes, episodeFromItem(client.link.URL, info.ID, seasonHint, epNum, item, info.Cover))
	}

	a.vodMu.Lock()
	if a.cat != nil {
		if a.cat.SeriesInfo == nil {
			a.cat.SeriesInfo = map[string]seriesDetails{}
		}
		a.cat.SeriesInfo[info.ID] = details
		a.cat.index()
		cat := a.cat
		a.vodMu.Unlock()
		_ = a.saveCatalog(cat)
		return details, nil
	}
	a.vodMu.Unlock()
	return details, nil
}

func sortSeriesEpisodes(episodes []episode) {
	sort.SliceStable(episodes, func(i, j int) bool {
		if episodes[i].Season == episodes[j].Season {
			return episodes[i].EpisodeNum < episodes[j].EpisodeNum
		}
		return episodes[i].Season < episodes[j].Season
	})
}

func movieFromItem(base, categoryID string, item portalItem) movie {
	id := itemFID(item)
	return movie{
		ID:          id,
		Name:        strings.TrimSpace(item.Title),
		CategoryID:  categoryID,
		Icon:        artworkURL(base, item.Img, item.ImgLR),
		Plot:        strings.TrimSpace(item.Description),
		Year:        item.Year.String(),
		Duration:    item.Duration.String(),
		DurationSec: parseDuration(item.Duration.String()),
		FID:         id,
	}
}

func episodeFromItem(base, seriesID string, seasonHint, fallbackNum int, item portalItem, seriesCover string) episode {
	id := itemFID(item)
	season, ep := parseSeasonEpisode(item.Title)
	if season == 0 {
		season = seasonHint
	}
	if ep == 0 {
		ep = fallbackNum
	}
	icon := artworkURL(base, item.Img, item.ImgLR)
	if icon == "" {
		icon = seriesCover
	}
	return episode{
		ID:          id,
		SeriesID:    seriesID,
		Season:      season,
		EpisodeNum:  ep,
		Title:       strings.TrimSpace(item.Title),
		FID:         id,
		Duration:    item.Duration.String(),
		DurationSec: parseDuration(item.Duration.String()),
		Plot:        strings.TrimSpace(item.Description),
		Icon:        icon,
	}
}

func (a *app) ensureEpisodeArtwork(seriesID string, details seriesDetails) seriesDetails {
	if !fillEpisodeArtwork(&details) {
		return details
	}
	a.vodMu.Lock()
	if a.cat != nil {
		if a.cat.SeriesInfo == nil {
			a.cat.SeriesInfo = map[string]seriesDetails{}
		}
		a.cat.SeriesInfo[seriesID] = details
		a.cat.index()
		cat := a.cat
		a.vodMu.Unlock()
		_ = a.saveCatalog(cat)
		return details
	}
	a.vodMu.Unlock()
	return details
}

func fillEpisodeArtwork(details *seriesDetails) bool {
	if details == nil || strings.TrimSpace(details.Info.Cover) == "" {
		return false
	}
	changed := false
	for i := range details.Episodes {
		if strings.TrimSpace(details.Episodes[i].Icon) == "" {
			details.Episodes[i].Icon = details.Info.Cover
			changed = true
		}
	}
	return changed
}

func classifyItems(title string, items []portalItem) string {
	seriesCount, streamCount := 0, 0
	for _, item := range items {
		switch item.Type {
		case "multistream":
			seriesCount++
		case "stream":
			streamCount++
		}
	}
	if seriesCount > 0 && seriesCount >= streamCount {
		return "series"
	}
	lower := strings.ToLower(title)
	if strings.Contains(lower, "сериал") || strings.Contains(lower, "series") || isTVCategory(title) {
		return "series"
	}
	return "vod"
}

func skipCategory(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	return strings.Contains(lower, "продолжить")
}

func parseSeasonEpisode(title string) (int, int) {
	if m := seasonEpisodeRE.FindStringSubmatch(title); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		e, _ := strconv.Atoi(m[2])
		return s, e
	}
	season := parseSeason(title)
	ep := 0
	if m := episodeOnlyRE.FindStringSubmatch(title); len(m) == 2 {
		ep, _ = strconv.Atoi(m[1])
	}
	return season, ep
}

func parseSeason(title string) int {
	if m := seasonOnlyRE.FindStringSubmatch(title); len(m) == 2 {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func parseDuration(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if n, err := strconv.Atoi(value); err == nil {
		if n > 1000 {
			return n
		}
		return n * 60
	}
	parts := strings.Split(value, ":")
	if len(parts) == 3 {
		h, _ := strconv.Atoi(parts[0])
		m, _ := strconv.Atoi(parts[1])
		s, _ := strconv.Atoi(parts[2])
		return h*3600 + m*60 + s
	}
	if len(parts) == 2 {
		m, _ := strconv.Atoi(parts[0])
		s, _ := strconv.Atoi(parts[1])
		return m*60 + s
	}
	digits := strings.Map(func(r rune) rune {
		if unicode.IsDigit(r) {
			return r
		}
		return -1
	}, value)
	n, _ := strconv.Atoi(digits)
	return n * 60
}

func (a *app) portal() (*portalClient, error) {
	cfg := a.currentConfig()
	if cfg.PortalDisabled {
		return nil, fmt.Errorf("VPortal отключён")
	}
	link, err := parsePortalLink(cfg.PortalLink)
	if err != nil {
		return nil, err
	}
	return newPortalClient(link, a.client), nil
}

func (a *app) portalKey() string {
	link, err := parsePortalLink(a.currentConfig().PortalLink)
	if err != nil {
		return ""
	}
	return link.Key
}

func (c *catalog) stripSecretURLs(key string) bool {
	if c == nil || key == "" {
		return false
	}
	changed := false
	for i := range c.Movies {
		if strings.Contains(c.Movies[i].FallbackURL, key) {
			c.Movies[i].FallbackURL = ""
			changed = true
		}
	}
	if c.SeriesInfo == nil {
		return changed
	}
	for id, details := range c.SeriesInfo {
		for i := range details.Episodes {
			if strings.Contains(details.Episodes[i].FallbackURL, key) {
				details.Episodes[i].FallbackURL = ""
				changed = true
			}
		}
		c.SeriesInfo[id] = details
	}
	return changed
}

func (a *app) setStatus(fn func(*catalogStatus)) {
	a.vodMu.Lock()
	fn(&a.vod)
	a.vodMu.Unlock()
}

func safeError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	msg = strings.ReplaceAll(msg, "\n", " ")
	if len(msg) > 180 {
		msg = msg[:180]
	}
	return msg
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func addedFromFID(fid string) string {
	n, err := strconv.ParseInt(strings.TrimSpace(fid), 10, 64)
	if err != nil || n <= 0 || n > 9_999_999_999 {
		return ""
	}
	return fmt.Sprintf("%010d", n)
}

func seriesAddedValue(item series) string {
	if value := addedFromFID(item.FID); value != "" {
		return value
	}
	if value := addedFromFID(item.ID); value != "" {
		return value
	}
	return addedFromFID(item.Added)
}

func latestSeriesAdded(items []series) string {
	best := ""
	for _, item := range items {
		value := seriesAddedValue(item)
		if value > best {
			best = value
		}
	}
	return best
}

func (c *catalog) stampAddedFromFID() bool {
	if c == nil {
		return false
	}
	changed := false
	for i := range c.Movies {
		added := addedFromFID(firstNonEmpty(c.Movies[i].FID, c.Movies[i].ID))
		if c.Movies[i].Added != added {
			c.Movies[i].Added = added
			changed = true
		}
	}
	for i := range c.Series {
		added := addedFromFID(firstNonEmpty(c.Series[i].FID, c.Series[i].ID))
		if c.Series[i].Added != added {
			c.Series[i].Added = added
			changed = true
		}
	}
	return changed
}
