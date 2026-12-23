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
	"strings"
	"sync"
	"time"
)

const (
	defaultOMDbBaseURL = "https://www.omdbapi.com/"
	omdbMetaVersion    = 5
)

type omdbCache struct {
	Series map[string]tmdbEntry `json:"series"`
}

type omdbResponse struct {
	Response string `json:"Response"`
	Title    string `json:"Title"`
	Year     string `json:"Year"`
	Poster   string `json:"Poster"`
	Plot     string `json:"Plot"`
	IMDbID   string `json:"imdbID"`
	Type     string `json:"Type"`
}

func (a *app) omdbCachePath() string {
	return filepath.Join(a.currentConfig().DataDir, "omdb-stills.json")
}

func (a *app) loadOMDbCache() {
	a.omdb = &omdbCache{Series: map[string]tmdbEntry{}}
	data, err := os.ReadFile(a.omdbCachePath())
	if err != nil {
		return
	}
	var cache omdbCache
	if json.Unmarshal(data, &cache) != nil || cache.Series == nil {
		return
	}
	a.omdb = &cache
}

func (a *app) saveOMDbCache() error {
	if a.omdb == nil {
		return nil
	}
	raw, err := json.Marshal(a.omdb)
	if err != nil {
		return err
	}
	tmp := a.omdbCachePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.omdbCachePath())
}

func (a *app) applyOMDbStills(ctx context.Context, details seriesDetails) seriesDetails {
	if strings.TrimSpace(a.currentConfig().IMDbAPIKey) == "" || details.Info.ID == "" {
		return details
	}
	needed := strings.TrimSpace(details.Info.Plot) == ""
	for _, ep := range details.Episodes {
		if episodeNeedsArtwork(ep, details.Info.Cover) || strings.TrimSpace(ep.Plot) == "" {
			needed = true
			break
		}
	}
	if !needed {
		return details
	}
	entry := a.omdbMeta(ctx, details)
	if entry.Miss || entry.FetchedAt.IsZero() {
		return details
	}
	return applySeriesMeta(details, entry)
}

func (a *app) omdbMeta(ctx context.Context, details seriesDetails) tmdbEntry {
	a.omdbMu.Lock()
	defer a.omdbMu.Unlock()
	if a.omdb == nil {
		a.omdb = &omdbCache{Series: map[string]tmdbEntry{}}
	}
	if entry, ok := a.omdb.Series[details.Info.ID]; ok && tmdbEntryFresh(entry) && entry.MetaVersion >= omdbMetaVersion && artworkCacheCovers(entry, details) {
		return entry
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	entry, err := a.fetchOMDbStills(ctx, details)
	if err != nil {
		return tmdbEntry{}
	}
	a.omdb.Series[details.Info.ID] = entry
	_ = a.saveOMDbCache()
	return entry
}

func (a *app) fetchOMDbStills(ctx context.Context, details seriesDetails) (tmdbEntry, error) {
	query, _ := splitSeriesTitle(details.Info.Name)
	titleSeason := seriesArtworkSeasonHint(details)
	if query == "" {
		return tmdbEntry{Miss: true, MetaVersion: omdbMetaVersion, FetchedAt: time.Now()}, nil
	}
	titles := uniqueNonEmpty(append([]string{query}, a.kinopoiskSearchNames(details.Info.ID)...)...)
	show, err := a.lookupOMDbSeries(ctx, titles, a.kinopoiskSearchYear(details.Info.ID, details.Info.Year))
	if err != nil {
		return tmdbEntry{}, err
	}
	if show.IMDbID == "" {
		return tmdbEntry{Miss: true, MetaVersion: omdbMetaVersion, FetchedAt: time.Now()}, nil
	}
	seasons := tmdbLookupSeasons(details, titleSeason)
	stills := map[string]string{}
	plots := map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, season := range seasons {
		for _, ep := range details.Episodes {
			epSeason := ep.Season
			if titleSeason > 0 {
				epSeason = titleSeason
			}
			if epSeason != season {
				continue
			}
			wg.Add(1)
			go func(season, episode int) {
				defer wg.Done()
				select {
				case <-ctx.Done():
					return
				case sem <- struct{}{}:
				}
				defer func() { <-sem }()
				poster, plot, lookupErr := a.lookupOMDbEpisode(ctx, show.IMDbID, season, episode)
				if lookupErr != nil || (poster == "" && plot == "") {
					return
				}
				mu.Lock()
				if poster != "" {
					stills[stillKey(season, episode)] = poster
				}
				if plot != "" {
					plots[stillKey(season, episode)] = plot
				}
				mu.Unlock()
			}(season, ep.EpisodeNum)
		}
	}
	wg.Wait()
	if len(stills) == 0 && len(plots) == 0 && strings.TrimSpace(show.Plot) == "" {
		return tmdbEntry{Miss: true, MetaVersion: omdbMetaVersion, FetchedAt: time.Now()}, nil
	}
	poster := strings.TrimSpace(show.Poster)
	if !validStreamURL(poster) || strings.EqualFold(poster, "N/A") {
		poster = ""
	}
	return tmdbEntry{
		Season:      titleSeason,
		Seasons:     seasons,
		Stills:      stills,
		Plots:       plots,
		Poster:      poster,
		Plot:        cleanOMDbText(show.Plot),
		MetaVersion: omdbMetaVersion,
		FetchedAt:   time.Now(),
	}, nil
}

func (a *app) lookupOMDbSeries(ctx context.Context, titles []string, year string) (omdbResponse, error) {
	for _, title := range uniqueNonEmpty(titles...) {
		show, err := a.lookupOMDbSeriesTitle(ctx, title, year)
		if err != nil {
			return omdbResponse{}, err
		}
		if show.IMDbID != "" {
			return show, nil
		}
	}
	return omdbResponse{}, nil
}

func (a *app) lookupOMDbSeriesTitle(ctx context.Context, title, year string) (omdbResponse, error) {
	values := url.Values{}
	values.Set("apikey", a.currentConfig().IMDbAPIKey)
	values.Set("t", title)
	values.Set("type", "series")
	if strings.TrimSpace(year) != "" {
		values.Set("y", year)
	}
	var payload omdbResponse
	if err := a.omdbGET(ctx, values, &payload); err != nil {
		return omdbResponse{}, err
	}
	if payload.Response == "True" && payload.IMDbID != "" {
		return payload, nil
	}
	values.Del("y")
	if err := a.omdbGET(ctx, values, &payload); err != nil {
		return omdbResponse{}, err
	}
	if payload.Response != "True" {
		return omdbResponse{}, nil
	}
	return payload, nil
}

func (a *app) lookupOMDbEpisode(ctx context.Context, imdbID string, season, episode int) (string, string, error) {
	values := url.Values{}
	values.Set("apikey", a.currentConfig().IMDbAPIKey)
	values.Set("i", imdbID)
	values.Set("Season", fmt.Sprintf("%d", season))
	values.Set("Episode", fmt.Sprintf("%d", episode))
	values.Set("plot", "full")
	var payload omdbResponse
	if err := a.omdbGET(ctx, values, &payload); err != nil {
		return "", "", err
	}
	if payload.Response != "True" {
		return "", "", nil
	}
	poster := strings.TrimSpace(payload.Poster)
	if poster == "" || strings.EqualFold(poster, "N/A") || !validStreamURL(poster) {
		poster = ""
	}
	return poster, cleanOMDbText(payload.Plot), nil
}

func cleanOMDbText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || strings.EqualFold(value, "N/A") {
		return ""
	}
	return value
}

func (a *app) omdbGET(ctx context.Context, values url.Values, dest any) error {
	endpoint := strings.TrimRight(a.omdbBaseURL(), "/") + "/?" + values.Encode()
	if strings.HasSuffix(a.omdbBaseURL(), "/") {
		endpoint = a.omdbBaseURL() + "?" + values.Encode()
	}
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
		return fmt.Errorf("omdb request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("omdb response read failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("omdb http %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("omdb returned invalid json")
	}
	return nil
}

func (a *app) omdbBaseURL() string {
	if strings.TrimSpace(a.currentConfig().OMDbBaseURL) != "" {
		return a.currentConfig().OMDbBaseURL
	}
	return defaultOMDbBaseURL
}
