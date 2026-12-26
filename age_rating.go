package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ageStatusOK      = "ok"
	ageStatusUnknown = "unknown"

	defaultTMDBAgeBaseURL = "https://api.themoviedb.org/3"
)

var (
	errAgeRateLimit = errors.New("api daily rate limit reached")
	errAgeAuth      = errors.New("api key rejected")
)

type httpStatusError struct {
	Code int
}

func (e httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d", e.Code)
}

func isHTTPStatus(err error, code int) bool {
	var status httpStatusError
	return errors.As(err, &status) && status.Code == code
}

const (
	// ageCacheSchemaKey marks the cache format. Entries written by older builds
	// stored API failures as "unknown" and are dropped once on load.
	ageCacheSchemaKey    = "_schema"
	ageCacheSchemaStatus = "v2"
	// maxTransientAgeErrors stops a scan when the age services keep failing.
	maxTransientAgeErrors = 5
)

type ageRatingEntry struct {
	Age       int       `json:"age"`
	Source    string    `json:"source,omitempty"`
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checkedAt"`
}

type ageRatingCandidate struct {
	Key         string
	Name        string
	Year        string
	KinopoiskID string
	IMDbID      string
	IsSeries    bool
}

type ageRatingStore struct {
	path string

	mu           sync.RWMutex
	entries      map[string]ageRatingEntry
	running      bool
	currentTitle string
	scanPos      int
	scanTotal    int
	tmdbPaused   time.Time
	kpPaused     time.Time
	omdbPaused   time.Time
	nextRunAt    time.Time
	resumeTimer  *time.Timer
	lastError    string
	dirty        int
}

func newAgeRatingStore(dataDir string) *ageRatingStore {
	s := &ageRatingStore{
		path:    filepath.Join(dataDir, "age-ratings.json"),
		entries: map[string]ageRatingEntry{},
	}
	s.load()
	return s
}

func (s *ageRatingStore) load() {
	m := map[string]ageRatingEntry{}
	raw, err := os.ReadFile(s.path)
	if err == nil {
		var parsed map[string]ageRatingEntry
		if json.Unmarshal(raw, &parsed) == nil && parsed != nil {
			m = parsed
		}
	}
	if m[ageCacheSchemaKey].Status != ageCacheSchemaStatus {
		dropped := 0
		for key, entry := range m {
			if entry.Status == ageStatusUnknown {
				delete(m, key)
				dropped++
			}
		}
		if dropped > 0 {
			log.Printf("age ratings: dropped %d unverified entries from older cache, they will be checked again", dropped)
		}
		m[ageCacheSchemaKey] = ageRatingEntry{Status: ageCacheSchemaStatus, CheckedAt: time.Now()}
		s.mu.Lock()
		s.entries = m
		_ = s.saveLocked()
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	s.entries = m
	s.mu.Unlock()
}

func (s *ageRatingStore) saveLocked() error {
	raw, err := json.Marshal(s.entries)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *ageRatingStore) get(key string) (ageRatingEntry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.entries[key]
	return e, ok
}

func (s *ageRatingStore) set(key string, entry ageRatingEntry) {
	s.mu.Lock()
	s.entries[key] = entry
	s.dirty++
	if s.dirty >= 20 {
		_ = s.saveLocked()
		s.dirty = 0
	}
	s.mu.Unlock()
}

func (s *ageRatingStore) flush() {
	s.mu.Lock()
	if s.dirty > 0 {
		_ = s.saveLocked()
		s.dirty = 0
	}
	s.mu.Unlock()
}

func (s *ageRatingStore) setError(msg string) {
	s.mu.Lock()
	s.lastError = msg
	s.mu.Unlock()
}

func parseKinopoiskAgeLimit(raw string) (int, bool) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	raw = strings.TrimPrefix(raw, "age")
	raw = strings.TrimSuffix(raw, "+")
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > 21 {
		return 0, false
	}
	return n, true
}

func parseMPAAAge(raw string) (int, bool) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "G", "TV-Y", "TV-G", "APPROVED", "PASSED":
		return 0, true
	case "PG", "TV-Y7", "TV-Y7-FV", "TV-PG":
		return 6, true
	case "PG-13", "PG13", "TV-14":
		return 12, true
	case "R", "TV-MA", "NC-17", "NC17", "X":
		return 18, true
	default:
		return 0, false
	}
}

func splitSearchTitles(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		key := strings.ToLower(s)
		if !seen[key] {
			seen[key] = true
			out = append(out, s)
		}
	}
	if strings.Contains(name, " / ") {
		for _, part := range strings.Split(name, " / ") {
			add(part)
		}
	} else {
		add(name)
	}
	return out
}

func (a *app) lookupKinopoiskAge(ctx context.Context, cand ageRatingCandidate) (int, bool, error) {
	cfg := a.currentConfig()
	if strings.TrimSpace(cfg.KinopoiskAPIKey) == "" {
		return 0, false, nil
	}
	kpID := strings.TrimSpace(cand.KinopoiskID)
	if kpID == "" {
		// Search by title + year (use first Russian part if "RU / EN")
		titles := splitSearchTitles(cand.Name)
		query := cand.Name
		if len(titles) > 0 {
			query = titles[0]
		}
		base := strings.TrimRight(firstNonEmpty(cfg.KinopoiskBaseURL, defaultKinopoiskBaseURL), "/")
		q := url.Values{}
		q.Set("keyword", query)
		q.Set("page", "1")
		var searchResp struct {
			Films []struct {
				FilmID int    `json:"filmId"`
				Year   string `json:"year"`
			} `json:"films"`
		}
		if err := a.ageHTTPGet(ctx, base+"/api/v2.1/films/search-by-keyword?"+q.Encode(), map[string]string{
			"X-API-KEY": cfg.KinopoiskAPIKey,
		}, &searchResp); err != nil {
			return 0, false, err
		}
		for _, f := range searchResp.Films {
			if f.FilmID <= 0 {
				continue
			}
			if cand.Year == "" || f.Year == cand.Year {
				kpID = strconv.Itoa(f.FilmID)
				break
			}
		}
		if kpID == "" && len(searchResp.Films) > 0 && searchResp.Films[0].FilmID > 0 {
			kpID = strconv.Itoa(searchResp.Films[0].FilmID)
		}
		if kpID == "" {
			return 0, false, nil
		}
	}

	base := strings.TrimRight(firstNonEmpty(cfg.KinopoiskBaseURL, defaultKinopoiskBaseURL), "/")
	var film struct {
		RatingAgeLimits string `json:"ratingAgeLimits"`
		RatingMpaa      string `json:"ratingMpaa"`
	}
	if err := a.ageHTTPGet(ctx, base+"/api/v2.2/films/"+url.PathEscape(kpID), map[string]string{
		"X-API-KEY": cfg.KinopoiskAPIKey,
	}, &film); err != nil {
		return 0, false, err
	}
	if age, ok := parseKinopoiskAgeLimit(film.RatingAgeLimits); ok {
		return age, true, nil
	}
	if age, ok := parseMPAAAge(film.RatingMpaa); ok {
		return age, true, nil
	}
	return 0, false, nil
}

func (a *app) lookupOMDbAge(ctx context.Context, cand ageRatingCandidate) (int, bool, error) {
	cfg := a.currentConfig()
	if strings.TrimSpace(cfg.IMDbAPIKey) == "" {
		return 0, false, nil
	}
	base := strings.TrimRight(firstNonEmpty(cfg.OMDbBaseURL, defaultOMDbBaseURL), "/")
	q := url.Values{}
	q.Set("apikey", cfg.IMDbAPIKey)
	if cand.IMDbID != "" {
		q.Set("i", cand.IMDbID)
	} else {
		titles := splitSearchTitles(cand.Name)
		title := cand.Name
		if len(titles) > 0 {
			// OMDb works best with the original/English part ("RU / EN" -> last part).
			title = titles[len(titles)-1]
		}
		q.Set("t", title)
		if cand.Year != "" {
			q.Set("y", cand.Year)
		}
		if cand.IsSeries {
			q.Set("type", "series")
		} else {
			q.Set("type", "movie")
		}
	}
	var resp struct {
		Response string `json:"Response"`
		Error    string `json:"Error"`
		Rated    string `json:"Rated"`
	}
	if err := a.ageHTTPGet(ctx, base+"/?"+q.Encode(), nil, &resp); err != nil {
		return 0, false, err
	}
	if strings.EqualFold(resp.Response, "False") {
		if strings.Contains(strings.ToLower(resp.Error), "limit") {
			return 0, false, errAgeRateLimit
		}
		return 0, false, nil
	}
	if age, ok := parseMPAAAge(resp.Rated); ok {
		return age, true, nil
	}
	return 0, false, nil
}

func (a *app) ageHTTPGet(ctx context.Context, rawURL string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	client := a.client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPaymentRequired || resp.StatusCode == http.StatusTooManyRequests {
		return errAgeRateLimit
	}
	if resp.StatusCode == http.StatusUnauthorized {
		// OMDb answers 401 "Request limit reached!" when the daily quota is used up
		// and 401 "Invalid API key!" for a bad key. Kinopoisk uses 401 for a bad token.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if strings.Contains(strings.ToLower(string(body)), "limit") {
			return errAgeRateLimit
		}
		return errAgeAuth
	}
	if resp.StatusCode != http.StatusOK {
		return httpStatusError{Code: resp.StatusCode}
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (a *app) kidsCandidates() []ageRatingCandidate {
	kino := a.kinoSource().snapshot().vod
	if kino == nil {
		return nil
	}
	out := make([]ageRatingCandidate, 0)
	seen := map[string]bool{}
	for _, m := range kino.movies {
		key := "movie:" + m.ID
		if seen[key] || !isKidsItemCandidate(m.Genre, m.CategoryID) {
			continue
		}
		seen[key] = true
		out = append(out, ageRatingCandidate{
			Key: key, Name: m.Name, Year: m.Year,
			KinopoiskID: m.KinopoiskID, IMDbID: m.IMDbID, IsSeries: false,
		})
	}
	for _, s := range kino.series {
		key := "series:" + s.ID
		if seen[key] || !isKidsItemCandidate(s.Genre, s.CategoryID) {
			continue
		}
		seen[key] = true
		out = append(out, ageRatingCandidate{
			Key: key, Name: s.Name, Year: s.Year,
			KinopoiskID: s.KinopoiskID, IMDbID: s.IMDbID, IsSeries: true,
		})
	}
	return out
}

func (a *app) kidsStatus() map[string]any {
	cands := a.kidsCandidates()
	maxAge := normalizeKidsMaxAge(a.currentConfig().KidsMaxAge)
	checked, passed, pending := 0, 0, 0
	running := false
	currentTitle := ""
	scanPos, scanTotal := 0, 0
	kpPaused, omdbPaused, tmdbPaused := false, false, false
	nextRunAt := ""
	lastErr := ""
	now := time.Now()
	if a.ageRatings != nil {
		a.ageRatings.mu.RLock()
		running = a.ageRatings.running
		currentTitle = a.ageRatings.currentTitle
		scanPos = a.ageRatings.scanPos
		scanTotal = a.ageRatings.scanTotal
		kpPaused = now.Before(a.ageRatings.kpPaused)
		omdbPaused = now.Before(a.ageRatings.omdbPaused)
		tmdbPaused = now.Before(a.ageRatings.tmdbPaused)
		if !running && now.Before(a.ageRatings.nextRunAt) {
			nextRunAt = a.ageRatings.nextRunAt.UTC().Format(time.RFC3339)
		}
		lastErr = a.ageRatings.lastError
		for _, c := range cands {
			if e, ok := a.ageRatings.entries[c.Key]; ok {
				checked++
				if e.Status == ageStatusOK && e.Age <= maxAge {
					passed++
				}
			} else {
				pending++
			}
		}
		a.ageRatings.mu.RUnlock()
	} else {
		pending = len(cands)
	}
	state := "idle"
	switch {
	case running:
		state = "running"
	case nextRunAt != "":
		state = "paused"
	case lastErr != "":
		state = "error"
	case len(cands) > 0 && pending == 0:
		state = "done"
	}
	return map[string]any{
		"candidates":   len(cands),
		"checked":      checked,
		"passed":       passed,
		"pending":      pending,
		"running":      running,
		"state":        state,
		"currentTitle": currentTitle,
		"scanPos":      scanPos,
		"scanTotal":    scanTotal,
		"nextRunAt":    nextRunAt,
		"kpPaused":     kpPaused,
		"omdbPaused":   omdbPaused,
		"tmdbPaused":   tmdbPaused,
		"lastError":    lastErr,
		"maxAge":       maxAge,
	}
}

func (a *app) scheduleKidsResume(at time.Time) {
	if a.ageRatings == nil || at.IsZero() {
		return
	}
	delay := time.Until(at)
	if delay < time.Second {
		delay = time.Second
	}
	a.ageRatings.mu.Lock()
	if a.ageRatings.resumeTimer != nil {
		a.ageRatings.resumeTimer.Stop()
	}
	a.ageRatings.nextRunAt = at
	a.ageRatings.resumeTimer = time.AfterFunc(delay, func() {
		a.startKidsAgeScan()
	})
	a.ageRatings.mu.Unlock()
}

func (a *app) startKidsAgeScan() bool {
	if a.ageRatings == nil {
		return false
	}
	a.ageRatings.mu.Lock()
	if a.ageRatings.running {
		a.ageRatings.mu.Unlock()
		return false
	}
	if a.ageRatings.resumeTimer != nil {
		a.ageRatings.resumeTimer.Stop()
		a.ageRatings.resumeTimer = nil
	}
	a.ageRatings.nextRunAt = time.Time{}
	a.ageRatings.currentTitle = ""
	a.ageRatings.running = true
	a.ageRatings.lastError = ""
	a.ageRatings.mu.Unlock()

	go a.runKidsAgeScan(context.Background())
	return true
}

func tmdbRequestAuth(rawURL, key string) (string, map[string]string) {
	key = strings.TrimSpace(key)
	// TMDB v4 Read Access Tokens are JWTs (long, contain dots); v3 keys are 32-char hex.
	if strings.Contains(key, ".") || len(key) > 64 {
		return rawURL, map[string]string{"Authorization": "Bearer " + key}
	}
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return rawURL + sep + "api_key=" + url.QueryEscape(key), nil
}

func parseTMDBCertification(raw string) (int, bool) {
	if age, ok := parseKinopoiskAgeLimit(raw); ok {
		return age, true
	}
	return parseMPAAAge(raw)
}

func (a *app) lookupTMDBAge(ctx context.Context, cand ageRatingCandidate) (int, bool, error) {
	cfg := a.currentConfig()
	key := strings.TrimSpace(cfg.TMDBAPIKey)
	if key == "" {
		return 0, false, nil
	}
	base := strings.TrimRight(firstNonEmpty(cfg.TMDBBaseURL, defaultTMDBAgeBaseURL), "/")

	tmdbID := 0
	if a.tmdbIDs != nil {
		if id, ok := a.tmdbIDs.matchedID(cand.Key); ok {
			tmdbID = id
		}
	}
	if tmdbID == 0 && cand.IMDbID != "" {
		u, headers := tmdbRequestAuth(base+"/find/"+url.PathEscape(cand.IMDbID)+"?external_source=imdb_id", key)
		var findResp struct {
			MovieResults []struct {
				ID int `json:"id"`
			} `json:"movie_results"`
			TVResults []struct {
				ID int `json:"id"`
			} `json:"tv_results"`
		}
		if err := a.ageHTTPGet(ctx, u, headers, &findResp); err != nil {
			return 0, false, err
		}
		if cand.IsSeries && len(findResp.TVResults) > 0 {
			tmdbID = findResp.TVResults[0].ID
		} else if !cand.IsSeries && len(findResp.MovieResults) > 0 {
			tmdbID = findResp.MovieResults[0].ID
		}
	}

	if tmdbID == 0 && (a.tmdbIDs == nil || !a.tmdbIDs.ageChecked(cand.Key)) {
		path := "/search/movie"
		if cand.IsSeries {
			path = "/search/tv"
		}
		for _, title := range splitSearchTitles(cand.Name) {
			q := url.Values{}
			q.Set("query", title)
			q.Set("language", "ru-RU")
			if cand.Year != "" {
				if cand.IsSeries {
					q.Set("first_air_date_year", cand.Year)
				} else {
					q.Set("year", cand.Year)
				}
			}
			u, headers := tmdbRequestAuth(base+path+"?"+q.Encode(), key)
			var searchResp struct {
				Results []struct {
					ID int `json:"id"`
				} `json:"results"`
			}
			if err := a.ageHTTPGet(ctx, u, headers, &searchResp); err != nil {
				return 0, false, err
			}
			if len(searchResp.Results) > 0 {
				tmdbID = searchResp.Results[0].ID
				break
			}
		}
	}
	if tmdbID == 0 {
		return 0, false, nil
	}

	if cand.IsSeries {
		u, headers := tmdbRequestAuth(fmt.Sprintf("%s/tv/%d/content_ratings", base, tmdbID), key)
		var resp struct {
			Results []struct {
				ISO    string `json:"iso_3166_1"`
				Rating string `json:"rating"`
			} `json:"results"`
		}
		if err := a.ageHTTPGet(ctx, u, headers, &resp); err != nil {
			return 0, false, err
		}
		for _, want := range []string{"RU", "US"} {
			for _, r := range resp.Results {
				if strings.EqualFold(r.ISO, want) {
					if age, ok := parseTMDBCertification(r.Rating); ok {
						return age, true, nil
					}
				}
			}
		}
		for _, r := range resp.Results {
			if age, ok := parseTMDBCertification(r.Rating); ok {
				return age, true, nil
			}
		}
		return 0, false, nil
	}

	u, headers := tmdbRequestAuth(fmt.Sprintf("%s/movie/%d/release_dates", base, tmdbID), key)
	var resp struct {
		Results []struct {
			ISO          string `json:"iso_3166_1"`
			ReleaseDates []struct {
				Certification string `json:"certification"`
			} `json:"release_dates"`
		} `json:"results"`
	}
	if err := a.ageHTTPGet(ctx, u, headers, &resp); err != nil {
		return 0, false, err
	}
	for _, want := range []string{"RU", "US"} {
		for _, r := range resp.Results {
			if strings.EqualFold(r.ISO, want) {
				for _, rd := range r.ReleaseDates {
					if age, ok := parseTMDBCertification(rd.Certification); ok {
						return age, true, nil
					}
				}
			}
		}
	}
	for _, r := range resp.Results {
		for _, rd := range r.ReleaseDates {
			if age, ok := parseTMDBCertification(rd.Certification); ok {
				return age, true, nil
			}
		}
	}
	return 0, false, nil
}

func (a *app) runKidsAgeScan(ctx context.Context) {
	defer func() {
		a.ageRatings.flush()
		a.ageRatings.mu.Lock()
		a.ageRatings.running = false
		a.ageRatings.currentTitle = ""
		a.ageRatings.scanPos = 0
		a.ageRatings.scanTotal = 0
		a.ageRatings.mu.Unlock()
	}()

	cands := a.kidsCandidates()
	a.ageRatings.mu.Lock()
	a.ageRatings.scanPos = 0
	a.ageRatings.scanTotal = len(cands)
	a.ageRatings.mu.Unlock()

	tmdbRejected, kpRejected, omdbRejected := false, false, false
	transientErrs := 0
	hadDeferred := false
	for i, cand := range cands {
		if ctx.Err() != nil {
			return
		}
		a.ageRatings.mu.Lock()
		a.ageRatings.scanPos = i + 1
		a.ageRatings.mu.Unlock()
		if _, ok := a.ageRatings.get(cand.Key); ok {
			continue
		}
		now := time.Now()
		cfg := a.currentConfig()
		tmdbKey := strings.TrimSpace(cfg.TMDBAPIKey) != ""
		kpKey := strings.TrimSpace(cfg.KinopoiskAPIKey) != ""
		omdbKey := strings.TrimSpace(cfg.IMDbAPIKey) != ""
		a.ageRatings.mu.RLock()
		tmdbUntil := a.ageRatings.tmdbPaused
		kpUntil := a.ageRatings.kpPaused
		omdbUntil := a.ageRatings.omdbPaused
		canTMDB := tmdbKey && !tmdbRejected && !now.Before(tmdbUntil)
		canKP := kpKey && !kpRejected && !now.Before(kpUntil)
		canOMDb := omdbKey && !omdbRejected && !now.Before(omdbUntil)
		a.ageRatings.mu.RUnlock()
		if !canTMDB && !canKP && !canOMDb {
			msg := "достигнут лимит API, проверка продолжится позже"
			switch {
			case !tmdbKey && !kpKey && !omdbKey:
				msg = "добавьте ключ TMDB, Кинопоиска или OMDb в настройках"
			case tmdbRejected || kpRejected || omdbRejected:
				msg = "ключ API отклонён, проверьте его в настройках"
			default:
				var nextAt time.Time
				for _, pair := range []struct {
					has   bool
					until time.Time
				}{
					{tmdbKey, tmdbUntil},
					{kpKey, kpUntil},
					{omdbKey, omdbUntil},
				} {
					if pair.has && now.Before(pair.until) && (nextAt.IsZero() || pair.until.Before(nextAt)) {
						nextAt = pair.until
					}
				}
				if !nextAt.IsZero() {
					a.scheduleKidsResume(nextAt)
				}
			}
			a.ageRatings.setError(msg)
			return
		}

		a.ageRatings.mu.Lock()
		a.ageRatings.currentTitle = cand.Name
		a.ageRatings.mu.Unlock()

		// clean stays true only if every configured provider answered without an
		// error and without a rating. Otherwise the title stays pending and is checked
		// again later, instead of being cached as "unknown".
		clean := true
		tmdbDone := a.tmdbIDs != nil && a.tmdbIDs.ageChecked(cand.Key)
		if canTMDB && !tmdbDone {
			age, ok, err := a.lookupTMDBAge(ctx, cand)
			switch {
			case err == nil && ok:
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "tmdb", Status: ageStatusOK, CheckedAt: time.Now()})
				transientErrs = 0
				continue
			case errors.Is(err, errAgeRateLimit):
				a.ageRatings.mu.Lock()
				a.ageRatings.tmdbPaused = time.Now().Add(time.Minute)
				a.ageRatings.mu.Unlock()
				clean = false
			case errors.Is(err, errAgeAuth):
				tmdbRejected = true
				clean = false
				a.ageRatings.setError("TMDB отклонил ключ API, проверьте его в настройках")
			case err != nil:
				clean = false
				transientErrs++
			}
		} else if tmdbKey && !tmdbDone {
			clean = false
		}

		if canKP {
			age, ok, err := a.lookupKinopoiskAge(ctx, cand)
			switch {
			case err == nil && ok:
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
				transientErrs = 0
				continue
			case errors.Is(err, errAgeRateLimit):
				a.ageRatings.mu.Lock()
				a.ageRatings.kpPaused = time.Now().Add(12 * time.Hour)
				a.ageRatings.mu.Unlock()
				clean = false
			case errors.Is(err, errAgeAuth):
				kpRejected = true
				clean = false
				a.ageRatings.setError("Кинопоиск отклонил ключ API, проверьте его в настройках")
			case err != nil:
				clean = false
				transientErrs++
			}
		} else if kpKey {
			clean = false
		}

		if canOMDb {
			age, ok, err := a.lookupOMDbAge(ctx, cand)
			switch {
			case err == nil && ok:
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "omdb", Status: ageStatusOK, CheckedAt: time.Now()})
				transientErrs = 0
				continue
			case errors.Is(err, errAgeRateLimit):
				a.ageRatings.mu.Lock()
				a.ageRatings.omdbPaused = time.Now().Add(12 * time.Hour)
				a.ageRatings.mu.Unlock()
				clean = false
			case errors.Is(err, errAgeAuth):
				omdbRejected = true
				clean = false
				a.ageRatings.setError("OMDb отклонил ключ API, проверьте его в настройках")
			case err != nil:
				clean = false
				transientErrs++
			}
		} else if omdbKey {
			clean = false
		}

		if transientErrs >= maxTransientAgeErrors {
			a.ageRatings.setError("сервисы возрастов не отвечают, проверка остановлена; запустите её позже")
			return
		}
		if clean {
			a.ageRatings.set(cand.Key, ageRatingEntry{Age: 99, Source: "none", Status: ageStatusUnknown, CheckedAt: time.Now()})
			transientErrs = 0
		} else {
			hadDeferred = true
		}
	}
	if hadDeferred {
		now := time.Now()
		cfg := a.currentConfig()
		a.ageRatings.mu.RLock()
		tmdbUntil, kpUntil, omdbUntil := a.ageRatings.tmdbPaused, a.ageRatings.kpPaused, a.ageRatings.omdbPaused
		a.ageRatings.mu.RUnlock()
		var nextAt time.Time
		for _, pair := range []struct {
			has   bool
			until time.Time
		}{
			{strings.TrimSpace(cfg.TMDBAPIKey) != "", tmdbUntil},
			{strings.TrimSpace(cfg.KinopoiskAPIKey) != "", kpUntil},
			{strings.TrimSpace(cfg.IMDbAPIKey) != "", omdbUntil},
		} {
			if pair.has && now.Before(pair.until) && (nextAt.IsZero() || pair.until.Before(nextAt)) {
				nextAt = pair.until
			}
		}
		if !nextAt.IsZero() {
			a.scheduleKidsResume(nextAt)
		}
	}
	log.Printf("kids age scan finished: %d candidates", len(cands))
}

func (a *app) handleKidsAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, a.kidsStatus())
	case http.MethodPost:
		a.startKidsAgeScan()
		writeJSON(w, http.StatusOK, a.kidsStatus())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
