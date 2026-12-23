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
)

const (
	defaultKinopoiskBaseURL = "https://kinopoiskapiunofficial.tech"
	kinopoiskMetaVersion    = 5
)

type kinopoiskCache struct {
	Series map[string]tmdbEntry `json:"series"`
}

type kinopoiskSearchResponse struct {
	Films []kinopoiskFilm `json:"films"`
}

type kinopoiskFilm struct {
	FilmID           int    `json:"filmId"`
	NameRU           string `json:"nameRu"`
	NameEN           string `json:"nameEn"`
	NameOriginal     string `json:"nameOriginal"`
	Type             string `json:"type"`
	Year             any    `json:"year"`
	PosterURL        string `json:"posterUrl"`
	PosterURLPreview string `json:"posterUrlPreview"`
}

type kinopoiskFilmDetails struct {
	KinopoiskID     int     `json:"kinopoiskId"`
	NameRU          string  `json:"nameRu"`
	NameEN          string  `json:"nameEn"`
	NameOriginal    string  `json:"nameOriginal"`
	Description     string  `json:"description"`
	RatingKinopoisk float64 `json:"ratingKinopoisk"`
	Genres          []struct {
		Genre string `json:"genre"`
	} `json:"genres"`
}

type kinopoiskSeasonsResponse struct {
	Items []kinopoiskSeason `json:"items"`
}

type kinopoiskSeason struct {
	Number   int                `json:"number"`
	Episodes []kinopoiskEpisode `json:"episodes"`
}

type kinopoiskEpisode struct {
	SeasonNumber  int    `json:"seasonNumber"`
	EpisodeNumber int    `json:"episodeNumber"`
	NameRU        string `json:"nameRu"`
	NameEN        string `json:"nameEn"`
	Synopsis      string `json:"synopsis"`
}

type kinopoiskStaff struct {
	NameRU        string `json:"nameRu"`
	NameEN        string `json:"nameEn"`
	ProfessionKey string `json:"professionKey"`
}

type kinopoiskVideosResponse struct {
	Items []kinopoiskVideo `json:"items"`
}

type kinopoiskVideo struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Site string `json:"site"`
}

type kinopoiskImagesResponse struct {
	Items []struct {
		ImageURL   string `json:"imageUrl"`
		PreviewURL string `json:"previewUrl"`
	} `json:"items"`
}

func (a *app) kinopoiskCachePath() string {
	return filepath.Join(a.currentConfig().DataDir, "kinopoisk-stills.json")
}

func (a *app) loadKinopoiskCache() {
	a.kinopoisk = &kinopoiskCache{Series: map[string]tmdbEntry{}}
	data, err := os.ReadFile(a.kinopoiskCachePath())
	if err != nil {
		return
	}
	var cache kinopoiskCache
	if json.Unmarshal(data, &cache) != nil || cache.Series == nil {
		return
	}
	a.kinopoisk = &cache
}

func (a *app) saveKinopoiskCache() error {
	if a.kinopoisk == nil {
		return nil
	}
	raw, err := json.Marshal(a.kinopoisk)
	if err != nil {
		return err
	}
	tmp := a.kinopoiskCachePath() + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, a.kinopoiskCachePath())
}

func (a *app) applyKinopoiskArtwork(ctx context.Context, details seriesDetails) seriesDetails {
	if strings.TrimSpace(a.currentConfig().KinopoiskAPIKey) == "" || details.Info.ID == "" {
		return details
	}
	entry := a.kinopoiskMeta(ctx, details)
	if entry.Miss || entry.FetchedAt.IsZero() {
		return details
	}
	out := applySeriesMeta(details, entry)
	poster := entry.Stills["*"]
	if poster == "" {
		poster = entry.Poster
	}
	cover := strings.TrimSpace(details.Info.Cover)
	if poster != "" && (cover == "" || isPortalPoster(cover) || strings.TrimSpace(a.currentConfig().TMDBAPIKey) == "") {
		out.Episodes = append([]episode(nil), out.Episodes...)
		for i := range out.Episodes {
			icon := strings.TrimSpace(out.Episodes[i].Icon)
			if icon == cover || icon == betterPosterURL(cover) || isPortalPoster(icon) {
				out.Episodes[i].Icon = ""
			}
		}
		out.Info.Cover = poster
	}
	if strings.TrimSpace(out.Info.Cast) == "" {
		out.Info.Cast = entry.Cast
	}
	if strings.TrimSpace(out.Info.Director) == "" {
		out.Info.Director = entry.Director
	}
	if strings.TrimSpace(out.Info.Genre) == "" {
		out.Info.Genre = entry.Genre
	}
	if strings.TrimSpace(out.Info.Trailer) == "" {
		out.Info.Trailer = entry.Trailer
	}
	if strings.TrimSpace(out.Info.Rating) == "" {
		out.Info.Rating = entry.Rating
	}
	if strings.TrimSpace(out.Info.Backdrop) == "" {
		out.Info.Backdrop = entry.Backdrop
	}
	return out
}

func (a *app) cachedSeriesCover(seriesID, fallback string) string {
	if poster := a.cachedSeriesField(seriesID, "cover"); poster != "" {
		return poster
	}
	return fallback
}

func (a *app) cachedSeriesField(seriesID, field string) string {
	a.kinopoiskMu.Lock()
	defer a.kinopoiskMu.Unlock()
	if a.kinopoisk == nil {
		return ""
	}
	entry, ok := a.kinopoisk.Series[seriesID]
	if !ok || entry.Miss {
		return ""
	}
	switch field {
	case "cover":
		if poster := entry.Stills["*"]; poster != "" {
			return poster
		}
		return entry.Poster
	case "cast":
		return entry.Cast
	case "director":
		return entry.Director
	case "genre":
		return entry.Genre
	case "trailer":
		return entry.Trailer
	case "rating":
		return entry.Rating
	case "backdrop":
		return entry.Backdrop
	default:
		return ""
	}
}

func (a *app) kinopoiskMeta(ctx context.Context, details seriesDetails) tmdbEntry {
	a.kinopoiskMu.Lock()
	defer a.kinopoiskMu.Unlock()
	if a.kinopoisk == nil {
		a.kinopoisk = &kinopoiskCache{Series: map[string]tmdbEntry{}}
	}
	if entry, ok := a.kinopoisk.Series[details.Info.ID]; ok && tmdbEntryFresh(entry) && (entry.Miss || entry.MetaVersion >= kinopoiskMetaVersion) && artworkCacheCovers(entry, details) {
		return entry
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	entry, err := a.fetchKinopoiskArtwork(ctx, details)
	if err != nil {
		return tmdbEntry{}
	}
	a.kinopoisk.Series[details.Info.ID] = entry
	_ = a.saveKinopoiskCache()
	return entry
}

func (a *app) kinopoiskSearchNames(seriesID string) []string {
	a.kinopoiskMu.Lock()
	defer a.kinopoiskMu.Unlock()
	if a.kinopoisk == nil {
		return nil
	}
	entry, ok := a.kinopoisk.Series[seriesID]
	if !ok || entry.Miss {
		return nil
	}
	return uniqueNonEmpty(entry.OriginalName, entry.AltName)
}

func (a *app) kinopoiskSearchYear(seriesID, fallback string) string {
	a.kinopoiskMu.Lock()
	defer a.kinopoiskMu.Unlock()
	if a.kinopoisk == nil {
		return fallback
	}
	entry, ok := a.kinopoisk.Series[seriesID]
	if !ok || entry.Miss || strings.TrimSpace(entry.Year) == "" {
		return fallback
	}
	return entry.Year
}

func (a *app) pickKinopoiskSeries(ctx context.Context, films []kinopoiskFilm, query string, year, season int) (kinopoiskFilm, string) {
	candidates := rankKinopoiskFilms(films, query, year, season)
	if len(candidates) == 0 {
		return kinopoiskFilm{}, ""
	}
	if season <= 1 {
		return candidates[0].film, candidates[0].poster
	}
	limit := 3
	if len(candidates) < limit {
		limit = len(candidates)
	}
	for i := 0; i < limit; i++ {
		if a.kinopoiskHasSeason(ctx, candidates[i].film.FilmID, season) {
			return candidates[i].film, candidates[i].poster
		}
	}
	return candidates[0].film, candidates[0].poster
}

func (a *app) kinopoiskHasSeason(ctx context.Context, filmID, season int) bool {
	if filmID == 0 || season <= 0 {
		return false
	}
	var payload kinopoiskSeasonsResponse
	if err := a.kinopoiskGET(ctx, fmt.Sprintf("/api/v2.2/films/%d/seasons", filmID), nil, &payload); err != nil {
		return false
	}
	for _, item := range payload.Items {
		if item.Number == season && len(item.Episodes) > 0 {
			return true
		}
	}
	return false
}

func (a *app) fetchKinopoiskArtwork(ctx context.Context, details seriesDetails) (tmdbEntry, error) {
	query, _ := splitSeriesTitle(details.Info.Name)
	titleSeason := seriesArtworkSeasonHint(details)
	if query == "" {
		return tmdbEntry{Miss: true, MetaVersion: kinopoiskMetaVersion, FetchedAt: time.Now()}, nil
	}
	films, err := a.searchKinopoisk(ctx, query)
	if err != nil {
		return tmdbEntry{}, err
	}
	film, poster := a.pickKinopoiskSeries(ctx, films, query, atoiDefault(details.Info.Year), titleSeason)
	if film.FilmID == 0 || poster == "" {
		return tmdbEntry{Miss: true, MetaVersion: kinopoiskMetaVersion, FetchedAt: time.Now()}, nil
	}
	entry := tmdbEntry{
		KinopoiskID:  film.FilmID,
		Season:       titleSeason,
		Seasons:      tmdbLookupSeasons(details, titleSeason),
		Stills:       map[string]string{"*": poster},
		Poster:       poster,
		OriginalName: strings.TrimSpace(film.NameOriginal),
		AltName:      strings.TrimSpace(film.NameEN),
		Year:         strconv.Itoa(kinopoiskYear(film.Year)),
		Plots:        map[string]string{},
		Titles:       map[string]string{},
		MetaVersion:  kinopoiskMetaVersion,
		FetchedAt:    time.Now(),
	}
	if entry.Year == "0" {
		entry.Year = ""
	}
	a.fillKinopoiskDetails(ctx, &entry)
	a.fillKinopoiskEpisodes(ctx, details, &entry, titleSeason)
	a.fillKinopoiskStaff(ctx, &entry)
	a.fillKinopoiskTrailer(ctx, &entry)
	a.fillKinopoiskBackdrop(ctx, &entry)
	return entry, nil
}

func (a *app) fillKinopoiskDetails(ctx context.Context, entry *tmdbEntry) {
	if entry.KinopoiskID == 0 {
		return
	}
	var payload kinopoiskFilmDetails
	if err := a.kinopoiskGET(ctx, fmt.Sprintf("/api/v2.2/films/%d", entry.KinopoiskID), nil, &payload); err != nil {
		return
	}
	if name := strings.TrimSpace(payload.NameOriginal); name != "" {
		entry.OriginalName = name
	}
	if name := strings.TrimSpace(payload.NameEN); name != "" {
		entry.AltName = name
	}
	if plot := strings.TrimSpace(payload.Description); plot != "" && entry.Plot == "" {
		entry.Plot = plot
	}
	if payload.RatingKinopoisk > 0 {
		entry.Rating = strconv.FormatFloat(payload.RatingKinopoisk, 'f', -1, 64)
	}
	genres := make([]string, 0, len(payload.Genres))
	for _, item := range payload.Genres {
		if genre := strings.TrimSpace(item.Genre); genre != "" {
			genres = append(genres, genre)
		}
	}
	entry.Genre = strings.Join(genres, ", ")
}

func (a *app) fillKinopoiskEpisodes(ctx context.Context, details seriesDetails, entry *tmdbEntry, titleSeason int) {
	if entry.KinopoiskID == 0 {
		return
	}
	var payload kinopoiskSeasonsResponse
	if err := a.kinopoiskGET(ctx, fmt.Sprintf("/api/v2.2/films/%d/seasons", entry.KinopoiskID), nil, &payload); err != nil {
		return
	}
	bySeason := map[int]map[int]kinopoiskEpisode{}
	for _, season := range payload.Items {
		if season.Number <= 0 {
			continue
		}
		eps := map[int]kinopoiskEpisode{}
		for _, ep := range season.Episodes {
			eps[ep.EpisodeNumber] = ep
		}
		bySeason[season.Number] = eps
	}
	for _, ep := range details.Episodes {
		season := ep.Season
		if titleSeason > 0 {
			season = titleSeason
		}
		if season <= 0 {
			season = 1
		}
		found, ok := bySeason[season][ep.EpisodeNum]
		if !ok {
			continue
		}
		key := stillKey(season, ep.EpisodeNum)
		if title := firstNonEmpty(found.NameRU, found.NameEN); title != "" {
			entry.Titles[key] = title
		}
		if plot := strings.TrimSpace(found.Synopsis); plot != "" {
			entry.Plots[key] = plot
		}
	}
}

func (a *app) fillKinopoiskStaff(ctx context.Context, entry *tmdbEntry) {
	if entry.KinopoiskID == 0 {
		return
	}
	values := url.Values{}
	values.Set("filmId", strconv.Itoa(entry.KinopoiskID))
	var payload []kinopoiskStaff
	if err := a.kinopoiskGET(ctx, "/api/v1/staff", values, &payload); err != nil {
		return
	}
	actors := make([]string, 0, 8)
	for _, person := range payload {
		name := firstNonEmpty(person.NameRU, person.NameEN)
		if name == "" {
			continue
		}
		switch person.ProfessionKey {
		case "ACTOR":
			if len(actors) < 8 {
				actors = append(actors, name)
			}
		case "DIRECTOR":
			if entry.Director == "" {
				entry.Director = name
			} else if !strings.Contains(entry.Director, name) && strings.Count(entry.Director, ",") < 2 {
				entry.Director += ", " + name
			}
		}
	}
	entry.Cast = strings.Join(actors, ", ")
}

func (a *app) fillKinopoiskTrailer(ctx context.Context, entry *tmdbEntry) {
	if entry.KinopoiskID == 0 {
		return
	}
	var payload kinopoiskVideosResponse
	if err := a.kinopoiskGET(ctx, fmt.Sprintf("/api/v2.2/films/%d/videos", entry.KinopoiskID), nil, &payload); err != nil {
		return
	}
	fallback := ""
	seasonHint := ""
	if entry.Season > 0 {
		seasonHint = strconv.Itoa(entry.Season)
	}
	for _, video := range payload.Items {
		videoURL := strings.TrimSpace(video.URL)
		if videoURL == "" {
			continue
		}
		site := strings.ToUpper(video.Site)
		name := strings.ToLower(video.Name)
		if strings.Contains(site, "YOUTUBE") {
			entry.Trailer = videoURL
			return
		}
		isTrailer := strings.Contains(name, "трейлер") || strings.Contains(name, "trailer")
		if seasonHint != "" && isTrailer && strings.Contains(name, "сезон "+seasonHint) {
			entry.Trailer = videoURL
			return
		}
		if fallback == "" && isTrailer {
			fallback = videoURL
		}
		if fallback == "" {
			fallback = videoURL
		}
	}
	entry.Trailer = fallback
}

func (a *app) fillKinopoiskBackdrop(ctx context.Context, entry *tmdbEntry) {
	if entry.KinopoiskID == 0 {
		return
	}
	values := url.Values{}
	values.Set("type", "STILL")
	values.Set("page", "1")
	var payload kinopoiskImagesResponse
	if err := a.kinopoiskGET(ctx, fmt.Sprintf("/api/v2.2/films/%d/images", entry.KinopoiskID), values, &payload); err != nil {
		return
	}
	for _, item := range payload.Items {
		if url := firstValidImage(item.ImageURL, item.PreviewURL); url != "" {
			entry.Backdrop = url
			return
		}
	}
}

func (a *app) searchKinopoisk(ctx context.Context, query string) ([]kinopoiskFilm, error) {
	values := url.Values{}
	values.Set("keyword", query)
	values.Set("page", "1")
	var payload kinopoiskSearchResponse
	if err := a.kinopoiskGET(ctx, "/api/v2.1/films/search-by-keyword", values, &payload); err != nil {
		return nil, err
	}
	return payload.Films, nil
}

func (a *app) kinopoiskGET(ctx context.Context, path string, values url.Values, dest any) error {
	endpoint := strings.TrimRight(a.kinopoiskBaseURL(), "/") + path
	if encoded := values.Encode(); encoded != "" {
		endpoint += "?" + encoded
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-KEY", a.currentConfig().KinopoiskAPIKey)
	client := a.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("kinopoisk request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("kinopoisk response read failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("kinopoisk http %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("kinopoisk returned invalid json")
	}
	return nil
}

func (a *app) kinopoiskBaseURL() string {
	if strings.TrimSpace(a.currentConfig().KinopoiskBaseURL) != "" {
		return a.currentConfig().KinopoiskBaseURL
	}
	return defaultKinopoiskBaseURL
}

func pickKinopoiskPoster(films []kinopoiskFilm, query string, year int) string {
	_, poster := pickKinopoiskFilm(films, query, year, 0)
	return poster
}

func pickKinopoiskFilm(films []kinopoiskFilm, query string, year, season int) (kinopoiskFilm, string) {
	ranked := rankKinopoiskFilms(films, query, year, season)
	if len(ranked) == 0 {
		return kinopoiskFilm{}, ""
	}
	return ranked[0].film, ranked[0].poster
}

type kinopoiskCandidate struct {
	film   kinopoiskFilm
	poster string
	score  int
}

func rankKinopoiskFilms(films []kinopoiskFilm, query string, year, season int) []kinopoiskCandidate {
	want := normalizeTitle(query)
	var ranked []kinopoiskCandidate
	for _, film := range films {
		score := 0
		names := []string{film.NameRU, film.NameEN, film.NameOriginal}
		matched := false
		for _, name := range names {
			got := normalizeTitle(name)
			if got == "" {
				continue
			}
			if got == want {
				score = 100
				matched = true
				break
			}
			if strings.Contains(got, want) || strings.Contains(want, got) {
				score = 40
				matched = true
			}
		}
		if !matched {
			continue
		}
		filmType := strings.ToUpper(film.Type)
		if season > 1 && (filmType == "FILM" || strings.Contains(filmType, "MINI")) {
			continue
		}
		filmYear := kinopoiskYear(film.Year)
		if year > 0 && filmYear > 0 {
			if filmYear > year+1 {
				continue
			}
			diff := year - filmYear
			if diff < 0 {
				diff = -diff
			}
			if season > 1 {
				if filmYear <= year {
					score += 6
				}
			} else if diff <= 1 {
				score += 20
			} else if diff <= 8 {
				score += 8
			}
		}
		if strings.Contains(filmType, "TV") {
			score += 12
		} else if strings.Contains(filmType, "SERIES") {
			score += 6
		}
		poster := firstValidImage(film.PosterURL, film.PosterURLPreview)
		if poster == "" {
			continue
		}
		ranked = append(ranked, kinopoiskCandidate{film: film, poster: poster, score: score})
	}
	for i := 0; i < len(ranked); i++ {
		for j := i + 1; j < len(ranked); j++ {
			if ranked[j].score > ranked[i].score {
				ranked[i], ranked[j] = ranked[j], ranked[i]
			}
		}
	}
	return ranked
}

func uniqueNonEmpty(values ...string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		key := strings.ToLower(value)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, value)
	}
	return out
}

func kinopoiskYear(value any) int {
	switch n := value.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		year, _ := strconv.Atoi(strings.TrimSpace(n))
		if len(n) >= 4 {
			year, _ = strconv.Atoi(n[:4])
		}
		return year
	default:
		return 0
	}
}

func firstValidImage(values ...string) string {
	for _, value := range values {
		if validStreamURL(value) {
			return value
		}
	}
	return ""
}
