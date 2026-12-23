package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	defaultTMDBBaseURL   = "https://api.themoviedb.org/3"
	defaultTMDBImageBase = "https://image.tmdb.org/t/p/w300"
	tmdbMissTTL          = 7 * 24 * time.Hour
	tmdbHitTTL           = 30 * 24 * time.Hour
)

type tmdbCache struct {
	Series map[string]tmdbEntry `json:"series"`
}

type tmdbEntry struct {
	TMDBID       int               `json:"tmdbId,omitempty"`
	KinopoiskID  int               `json:"kinopoiskId,omitempty"`
	Season       int               `json:"season,omitempty"`
	Seasons      []int             `json:"seasons,omitempty"`
	Stills       map[string]string `json:"stills,omitempty"`
	Plots        map[string]string `json:"plots,omitempty"`
	Titles       map[string]string `json:"titles,omitempty"`
	Poster       string            `json:"poster,omitempty"`
	Backdrop     string            `json:"backdrop,omitempty"`
	Plot         string            `json:"plot,omitempty"`
	OriginalName string            `json:"originalName,omitempty"`
	AltName      string            `json:"altName,omitempty"`
	Year         string            `json:"year,omitempty"`
	Cast         string            `json:"cast,omitempty"`
	Director     string            `json:"director,omitempty"`
	Genre        string            `json:"genre,omitempty"`
	Trailer      string            `json:"trailer,omitempty"`
	Rating       string            `json:"rating,omitempty"`
	MetaVersion  int               `json:"metaVersion,omitempty"`
	Miss         bool              `json:"miss,omitempty"`
	FetchedAt    time.Time         `json:"fetchedAt"`
}

type tmdbSearchResponse struct {
	Results []tmdbShow `json:"results"`
}

type tmdbShow struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	OriginalName string  `json:"original_name"`
	FirstAirDate string  `json:"first_air_date"`
	Popularity   float64 `json:"popularity"`
	PosterPath   string  `json:"poster_path"`
	BackdropPath string  `json:"backdrop_path"`
	Overview     string  `json:"overview"`
}

type tmdbSeasonResponse struct {
	Episodes []tmdbEpisode `json:"episodes"`
}

type tmdbEpisode struct {
	EpisodeNumber int    `json:"episode_number"`
	StillPath     string `json:"still_path"`
	Name          string `json:"name"`
	Overview      string `json:"overview"`
}

const tmdbMetaVersion = 2

func (a *app) tmdbCachePath() string {
	return filepath.Join(a.currentConfig().DataDir, "tmdb-stills.json")
}

func (a *app) loadTMDBCache() {
	a.tmdb = &tmdbCache{Series: map[string]tmdbEntry{}}
	data, err := os.ReadFile(a.tmdbCachePath())
	if err != nil {
		return
	}
	var cache tmdbCache
	if json.Unmarshal(data, &cache) != nil || cache.Series == nil {
		return
	}
	a.tmdb = &cache
}

func (a *app) saveTMDBCache() error {
	if a.tmdb == nil {
		return nil
	}
	raw, err := json.Marshal(a.tmdb)
	if err != nil {
		return err
	}
	tmp := a.tmdbCachePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.tmdbCachePath())
}

func (a *app) applyTMDBStills(ctx context.Context, details seriesDetails) seriesDetails {
	if strings.TrimSpace(a.currentConfig().TMDBAPIKey) == "" || details.Info.ID == "" {
		return details
	}
	entry := a.tmdbMeta(ctx, details)
	if entry.Miss || entry.FetchedAt.IsZero() {
		return details
	}
	return applySeriesMeta(details, entry)
}

func (a *app) tmdbMeta(ctx context.Context, details seriesDetails) tmdbEntry {
	a.tmdbMu.Lock()
	defer a.tmdbMu.Unlock()
	if a.tmdb == nil {
		a.tmdb = &tmdbCache{Series: map[string]tmdbEntry{}}
	}
	if entry, ok := a.tmdb.Series[details.Info.ID]; ok && tmdbEntryFresh(entry) && (entry.Miss || entry.MetaVersion >= tmdbMetaVersion) && artworkCacheCovers(entry, details) {
		return entry
	}

	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	entry, err := a.fetchTMDBStills(ctx, details)
	if err != nil {
		return tmdbEntry{}
	}
	a.tmdb.Series[details.Info.ID] = entry
	_ = a.saveTMDBCache()
	return entry
}

func tmdbEntryFresh(entry tmdbEntry) bool {
	if entry.FetchedAt.IsZero() {
		return false
	}
	ttl := tmdbHitTTL
	if entry.Miss {
		ttl = tmdbMissTTL
	}
	return time.Since(entry.FetchedAt) < ttl
}

func (a *app) fetchTMDBStills(ctx context.Context, details seriesDetails) (tmdbEntry, error) {
	query, _ := splitSeriesTitle(details.Info.Name)
	titleSeason := seriesArtworkSeasonHint(details)
	if query == "" {
		return tmdbEntry{Miss: true, FetchedAt: time.Now()}, nil
	}
	year := atoiDefault(details.Info.Year)
	shows, err := a.searchTMDBShows(ctx, query)
	if err != nil {
		return tmdbEntry{}, err
	}
	if len(shows) == 0 {
		return tmdbEntry{Miss: true, FetchedAt: time.Now()}, nil
	}

	seasons := tmdbLookupSeasons(details, titleSeason)
	bestID := 0
	bestScore := -1
	stills := map[string]string{}
	plots := map[string]string{}
	titles := map[string]string{}
	var bestShow tmdbShow
	limit := 3
	if len(shows) < limit {
		limit = len(shows)
	}
	for i := 0; i < limit; i++ {
		show := shows[i]
		score := scoreTMDBShow(show, query, year)
		if score < 0 {
			continue
		}
		found := map[string]string{}
		foundPlots := map[string]string{}
		foundTitles := map[string]string{}
		okSeason := false
		for _, season := range seasons {
			episodes, seasonErr := a.fetchTMDBSeason(ctx, show.ID, season)
			if seasonErr != nil {
				continue
			}
			if len(episodes) == 0 {
				continue
			}
			okSeason = true
			for _, ep := range episodes {
				key := stillKey(season, ep.EpisodeNumber)
				if url := tmdbStillURL(a.tmdbImageBase(), ep.StillPath); url != "" {
					found[key] = url
				}
				if plot := strings.TrimSpace(ep.Overview); plot != "" {
					foundPlots[key] = plot
				}
				if title := strings.TrimSpace(ep.Name); title != "" {
					foundTitles[key] = title
				}
			}
		}
		if !okSeason {
			continue
		}
		score += len(found) + len(foundPlots)
		if score > bestScore {
			bestScore = score
			bestID = show.ID
			bestShow = show
			stills = found
			plots = foundPlots
			titles = foundTitles
		}
	}
	if bestID == 0 {
		return tmdbEntry{Miss: true, MetaVersion: tmdbMetaVersion, FetchedAt: time.Now()}, nil
	}
	return tmdbEntry{
		TMDBID:      bestID,
		Season:      titleSeason,
		Seasons:     seasons,
		Stills:      stills,
		Plots:       plots,
		Titles:      titles,
		Poster:      tmdbStillURL(strings.Replace(a.tmdbImageBase(), "/w300", "/w500", 1), bestShow.PosterPath),
		Backdrop:    tmdbStillURL(strings.Replace(a.tmdbImageBase(), "/w300", "/w780", 1), bestShow.BackdropPath),
		Plot:        strings.TrimSpace(bestShow.Overview),
		MetaVersion: tmdbMetaVersion,
		FetchedAt:   time.Now(),
	}, nil
}

func tmdbLookupSeasons(details seriesDetails, titleSeason int) []int {
	if titleSeason > 0 {
		return []int{titleSeason}
	}
	seen := map[int]bool{}
	var seasons []int
	for _, ep := range details.Episodes {
		season := ep.Season
		if season <= 0 {
			season = 1
		}
		if seen[season] {
			continue
		}
		seen[season] = true
		seasons = append(seasons, season)
	}
	if len(seasons) == 0 {
		return []int{1}
	}
	return seasons
}

func (a *app) searchTMDBShows(ctx context.Context, query string) ([]tmdbShow, error) {
	shows, err := a.searchTMDBShowsLang(ctx, query, "ru-RU")
	if err != nil {
		return nil, err
	}
	if len(shows) > 0 {
		return shows, nil
	}
	return a.searchTMDBShowsLang(ctx, query, "en-US")
}

func (a *app) searchTMDBShowsLang(ctx context.Context, query, lang string) ([]tmdbShow, error) {
	values := url.Values{}
	values.Set("api_key", a.currentConfig().TMDBAPIKey)
	values.Set("query", query)
	values.Set("language", lang)
	values.Set("include_adult", "false")
	var payload tmdbSearchResponse
	if err := a.tmdbGET(ctx, "/search/tv", values, &payload); err != nil {
		return nil, err
	}
	return payload.Results, nil
}

func (a *app) fetchTMDBSeason(ctx context.Context, showID, season int) ([]tmdbEpisode, error) {
	values := url.Values{}
	values.Set("api_key", a.currentConfig().TMDBAPIKey)
	values.Set("language", "ru-RU")
	var payload tmdbSeasonResponse
	path := fmt.Sprintf("/tv/%d/season/%d", showID, season)
	if err := a.tmdbGET(ctx, path, values, &payload); err != nil {
		return nil, err
	}
	return payload.Episodes, nil
}

func (a *app) tmdbGET(ctx context.Context, path string, values url.Values, dest any) error {
	endpoint := strings.TrimRight(a.tmdbBaseURL(), "/") + path + "?" + values.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	client := a.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("tmdb request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("tmdb response read failed")
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("tmdb not found")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("tmdb http %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("tmdb returned invalid json")
	}
	return nil
}

func (a *app) tmdbBaseURL() string {
	if strings.TrimSpace(a.currentConfig().TMDBBaseURL) != "" {
		return a.currentConfig().TMDBBaseURL
	}
	return defaultTMDBBaseURL
}

func (a *app) tmdbImageBase() string {
	if strings.TrimSpace(a.currentConfig().TMDBImageBase) != "" {
		return a.currentConfig().TMDBImageBase
	}
	return defaultTMDBImageBase
}

func tmdbStillURL(base, path string) string {
	path = strings.TrimSpace(path)
	if path == "" || !strings.HasPrefix(path, "/") || strings.Contains(path, "..") || strings.ContainsAny(path, " \t\r\n") {
		return ""
	}
	return strings.TrimRight(base, "/") + path
}

func splitSeriesTitle(name string) (string, int) {
	card := parseSeriesCard(name)
	if card.Title == "" {
		return strings.TrimSpace(name), 0
	}
	if card.SeasonStart > 0 && card.SeasonStart == card.SeasonEnd && !card.Pack {
		return card.Title, card.SeasonStart
	}
	return card.Title, 0
}

func parseSeriesSeason(name string) int {
	_, season := splitSeriesTitle(name)
	return season
}

func stillKey(season, episode int) string {
	if season <= 0 {
		season = 1
	}
	return strconv.Itoa(season) + ":" + strconv.Itoa(episode)
}

func scoreTMDBShow(show tmdbShow, query string, year int) int {
	want := normalizeTitle(query)
	name := normalizeTitle(show.Name)
	original := normalizeTitle(show.OriginalName)
	score := 0
	switch {
	case name == want || original == want:
		score += 100
	case strings.Contains(name, want) || strings.Contains(original, want) || strings.Contains(want, name):
		score += 40
	default:
		return -1
	}
	airYear := 0
	if len(show.FirstAirDate) >= 4 {
		airYear, _ = strconv.Atoi(show.FirstAirDate[:4])
	}
	if year > 0 && airYear > 0 {
		if airYear > year+1 {
			return -1
		}
		diff := year - airYear
		if diff < 0 {
			diff = -diff
		}
		if diff <= 1 {
			score += 20
		} else if diff <= 8 {
			score += 8
		}
	}
	if show.Popularity > 20 {
		score += 3
	}
	return score
}

func normalizeTitle(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "ё", "е")
	var b strings.Builder
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		if unicode.IsSpace(r) {
			b.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}
