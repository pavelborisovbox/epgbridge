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
	ageCacheSchemaStatus = "v3"
	ageCacheSchemaPrev   = "v2"
	// maxTransientAgeErrors stops a scan when the age services keep failing.
	maxTransientAgeErrors = 5
	// ageScanRetryDelay is how long a deferred scan waits before trying again
	// when no API pause time is known.
	ageScanRetryDelay = 10 * time.Minute
)

type ageRatingEntry struct {
	Age       int       `json:"age"`
	Source    string    `json:"source,omitempty"`
	Country   string    `json:"country,omitempty"`
	Russian   bool      `json:"russian,omitempty"`
	RUChecked bool      `json:"ruChecked,omitempty"`
	Status    string    `json:"status"`
	CheckedAt time.Time `json:"checkedAt"`
}

func ageIsRussian(entry ageRatingEntry) bool {
	if entry.Status != ageStatusOK {
		return false
	}
	if entry.Russian || strings.EqualFold(entry.Country, "RU") {
		return true
	}
	// Старые записи Кинопоиска без страны хранят российский возрастной порог.
	return entry.Source == "kinopoisk" && entry.Country == ""
}

func ageNeedsRussian(entry ageRatingEntry, ok bool, kinopoiskKey bool) bool {
	if ok && ageIsRussian(entry) {
		return false
	}
	if ok && entry.RUChecked {
		return false
	}
	if !ok {
		return true
	}
	if kinopoiskKey {
		return true
	}
	return entry.Source == "tmdb" && entry.Country == ""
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

	mu             sync.RWMutex
	entries        map[string]ageRatingEntry
	running        bool
	currentTitle   string
	scanPos        int
	scanTotal      int
	tmdbPaused     time.Time
	kpPaused       time.Time
	kpPausedKeys   map[string]time.Time
	kpRejectedKeys map[string]bool
	omdbPaused     time.Time
	nextRunAt      time.Time
	resumeTimer    *time.Timer
	lastError      string
	dirty          int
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
		if m[ageCacheSchemaKey].Status != ageCacheSchemaPrev {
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
		}
		marked := 0
		for key, entry := range m {
			if key == ageCacheSchemaKey {
				continue
			}
			if entry.Source == "kinopoisk" && entry.Status == ageStatusOK && !entry.Russian {
				entry.Russian = true
				entry.Country = "RU"
				m[key] = entry
				marked++
			}
		}
		if marked > 0 {
			log.Printf("age ratings: marked %d Kinopoisk ratings as Russian", marked)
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

func (a *app) waitAgePace(ctx context.Context) error {
	if a.agePace <= 0 {
		return nil
	}
	timer := time.NewTimer(a.agePace)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func kinopoiskTitleMatch(candName, nameRu, nameEn string) bool {
	want := map[string]bool{}
	for _, title := range splitSearchTitles(candName) {
		if key := normalizeTMDBTitle(title); key != "" {
			want[key] = true
		}
	}
	for _, got := range []string{nameRu, nameEn} {
		if key := normalizeTMDBTitle(got); key != "" && want[key] {
			return true
		}
	}
	return false
}

func (a *app) lookupKinopoiskAge(ctx context.Context, cand ageRatingCandidate) (int, bool, bool, error) {
	if !a.currentConfig().hasKinopoiskKey() {
		return 0, false, false, nil
	}
	keys := a.readyKinopoiskKeys()
	if len(keys) == 0 {
		if !a.kinopoiskResumeAt().IsZero() {
			return 0, false, false, errAgeRateLimit
		}
		return 0, false, false, errAgeAuth
	}
	var lastErr error
	sawLimit, sawAuth := false, false
	for _, key := range keys {
		age, russian, ok, err := a.lookupKinopoiskAgeWithKey(ctx, cand, key)
		switch {
		case err == nil:
			return age, russian, ok, nil
		case errors.Is(err, errAgeRateLimit):
			a.pauseKinopoiskKey(key)
			sawLimit = true
			lastErr = err
		case errors.Is(err, errAgeAuth):
			a.rejectKinopoiskKey(key)
			sawAuth = true
			lastErr = err
		default:
			return 0, false, false, err
		}
	}
	if sawLimit {
		return 0, false, false, errAgeRateLimit
	}
	if sawAuth {
		return 0, false, false, errAgeAuth
	}
	if lastErr != nil {
		return 0, false, false, lastErr
	}
	return 0, false, false, nil
}

func (a *app) lookupKinopoiskAgeWithKey(ctx context.Context, cand ageRatingCandidate, key string) (int, bool, bool, error) {
	cfg := a.currentConfig()
	kpID := strings.TrimSpace(cand.KinopoiskID)
	base := strings.TrimRight(firstNonEmpty(cfg.KinopoiskBaseURL, defaultKinopoiskBaseURL), "/")
	if kpID == "" {
		titles := splitSearchTitles(cand.Name)
		query := cand.Name
		if len(titles) > 0 {
			query = titles[0]
		}
		q := url.Values{}
		q.Set("keyword", query)
		q.Set("page", "1")
		var searchResp struct {
			Films []struct {
				FilmID int    `json:"filmId"`
				NameRu string `json:"nameRu"`
				NameEn string `json:"nameEn"`
				Year   string `json:"year"`
			} `json:"films"`
		}
		if err := a.waitAgePace(ctx); err != nil {
			return 0, false, false, err
		}
		if err := a.ageHTTPGet(ctx, base+"/api/v2.1/films/search-by-keyword?"+q.Encode(), map[string]string{
			"X-API-KEY": key,
		}, &searchResp); err != nil {
			return 0, false, false, err
		}
		matched := make([]string, 0, 1)
		for _, f := range searchResp.Films {
			if f.FilmID <= 0 || !kinopoiskTitleMatch(cand.Name, f.NameRu, f.NameEn) {
				continue
			}
			if cand.Year != "" && f.Year != cand.Year {
				continue
			}
			matched = append(matched, strconv.Itoa(f.FilmID))
		}
		if len(matched) != 1 {
			return 0, false, false, nil
		}
		kpID = matched[0]
	}

	var film struct {
		RatingAgeLimits string `json:"ratingAgeLimits"`
		RatingMpaa      string `json:"ratingMpaa"`
	}
	if err := a.waitAgePace(ctx); err != nil {
		return 0, false, false, err
	}
	if err := a.ageHTTPGet(ctx, base+"/api/v2.2/films/"+url.PathEscape(kpID), map[string]string{
		"X-API-KEY": key,
	}, &film); err != nil {
		return 0, false, false, err
	}
	if age, ok := parseKinopoiskAgeLimit(film.RatingAgeLimits); ok {
		return age, true, true, nil
	}
	if age, ok := parseMPAAAge(film.RatingMpaa); ok {
		return age, false, true, nil
	}
	return 0, false, false, nil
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

func (a *app) ageScanCandidates() []ageRatingCandidate {
	out := a.kidsCandidates()
	seen := make(map[string]bool, len(out))
	for _, cand := range out {
		seen[cand.Key] = true
	}
	for _, cand := range a.tmdbCandidates() {
		if cand.Key == "" || seen[cand.Key] {
			continue
		}
		seen[cand.Key] = true
		out = append(out, ageRatingCandidate{
			Key: cand.Key, Name: cand.Name, Year: cand.Year,
			KinopoiskID: cand.KinopoiskID, IMDbID: cand.IMDbID, IsSeries: cand.Series,
		})
	}
	return out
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
	cfg := a.currentConfig()
	maxAge := normalizeKidsMaxAge(cfg.KidsMaxAge)
	checked, passed, pending := 0, 0, 0
	russian, temporary, waitingRussian := 0, 0, 0
	kpKey := a.currentConfig().hasKinopoiskKey()
	running := false
	currentTitle := ""
	scanPos, scanTotal := 0, 0
	kpPaused, omdbPaused, tmdbPaused := !a.kinopoiskResumeAt().IsZero(), false, false
	nextRunAt := ""
	lastErr := ""
	now := time.Now()
	if a.ageRatings != nil {
		a.ageRatings.mu.RLock()
		running = a.ageRatings.running
		currentTitle = a.ageRatings.currentTitle
		scanPos = a.ageRatings.scanPos
		scanTotal = a.ageRatings.scanTotal
		omdbPaused = now.Before(a.ageRatings.omdbPaused)
		tmdbPaused = now.Before(a.ageRatings.tmdbPaused)
		if !running && now.Before(a.ageRatings.nextRunAt) {
			nextRunAt = a.ageRatings.nextRunAt.UTC().Format(time.RFC3339)
		}
		lastErr = a.ageRatings.lastError
		for _, c := range cands {
			e, ok := a.ageRatings.entries[c.Key]
			if ok {
				checked++
				if a.kidsRatingAllowed(e) {
					passed++
				}
				if ageIsRussian(e) {
					russian++
				} else if e.Status == ageStatusOK {
					temporary++
				}
			} else {
				pending++
			}
			if ageNeedsRussian(e, ok, kpKey) {
				waitingRussian++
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
	case len(cands) > 0 && pending == 0 && waitingRussian == 0:
		state = "done"
	}
	return map[string]any{
		"candidates":     len(cands),
		"checked":        checked,
		"passed":         passed,
		"pending":        pending,
		"russian":        russian,
		"temporary":      temporary,
		"waitingRussian": waitingRussian,
		"running":        running,
		"state":          state,
		"currentTitle":   currentTitle,
		"scanPos":        scanPos,
		"scanTotal":      scanTotal,
		"nextRunAt":      nextRunAt,
		"kpPaused":       kpPaused,
		"omdbPaused":     omdbPaused,
		"tmdbPaused":     tmdbPaused,
		"lastError":      lastErr,
		"maxAge":         maxAge,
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
		a.startKidsAgeScanNow()
	})
	a.ageRatings.mu.Unlock()
}

func (a *app) markRUChecked(key string) {
	entry, ok := a.ageRatings.get(key)
	if !ok || entry.RUChecked {
		return
	}
	entry.RUChecked = true
	a.ageRatings.set(key, entry)
}

func (a *app) ageScanNeeded() bool {
	if a.ageRatings == nil {
		return false
	}
	cfg := a.currentConfig()
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" && !cfg.hasKinopoiskKey() && strings.TrimSpace(cfg.IMDbAPIKey) == "" {
		return false
	}
	kpKey := cfg.hasKinopoiskKey()
	for _, cand := range a.ageScanCandidates() {
		entry, ok := a.ageRatings.get(cand.Key)
		if !ok || ageNeedsRussian(entry, true, kpKey) {
			return true
		}
	}
	return false
}

func (a *app) startKidsAgeScan() bool {
	return a.launchKidsAgeScan(false)
}

func (a *app) startKidsAgeScanNow() bool {
	return a.launchKidsAgeScan(true)
}

func (a *app) launchKidsAgeScan(force bool) bool {
	if a.ageRatings == nil || !a.ageScanNeeded() {
		return false
	}
	if !force && a.kidsAgeScanDeferred() {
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
	a.ageRatings.kpRejectedKeys = map[string]bool{}
	a.ageRatings.mu.Unlock()

	go a.runKidsAgeScan(context.Background())
	return true
}

// kidsAgeScanDeferred keeps a scheduled pause in place. A background retry may
// start early only when new titles are still unchecked and some age API can run.
func (a *app) kidsAgeScanDeferred() bool {
	a.ageRatings.mu.RLock()
	waiting := time.Now().Before(a.ageRatings.nextRunAt)
	a.ageRatings.mu.RUnlock()
	if !waiting {
		return false
	}
	return !a.ageScanHasUnchecked() || !a.ageProviderReady()
}

func (a *app) ageScanHasUnchecked() bool {
	for _, cand := range a.ageScanCandidates() {
		entry, ok := a.ageRatings.get(cand.Key)
		if !ok || (entry.Status != ageStatusOK && entry.Status != ageStatusUnknown) {
			return true
		}
	}
	return false
}

func (a *app) ageProviderReady() bool {
	cfg := a.currentConfig()
	now := time.Now()
	a.ageRatings.mu.RLock()
	tmdbUntil, omdbUntil := a.ageRatings.tmdbPaused, a.ageRatings.omdbPaused
	a.ageRatings.mu.RUnlock()
	if strings.TrimSpace(cfg.TMDBAPIKey) != "" && !now.Before(tmdbUntil) {
		return true
	}
	if cfg.hasKinopoiskKey() && a.kinopoiskResumeAt().IsZero() {
		return true
	}
	if strings.TrimSpace(cfg.IMDbAPIKey) != "" && !now.Before(omdbUntil) {
		return true
	}
	return false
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

func (a *app) lookupTMDBAge(ctx context.Context, cand ageRatingCandidate) (int, string, bool, error) {
	cfg := a.currentConfig()
	key := strings.TrimSpace(cfg.TMDBAPIKey)
	if key == "" {
		return 0, "", false, nil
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
			return 0, "", false, err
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
				return 0, "", false, err
			}
			if len(searchResp.Results) > 0 {
				tmdbID = searchResp.Results[0].ID
				break
			}
		}
	}
	if tmdbID == 0 {
		return 0, "", false, nil
	}
	return a.fetchTMDBCertification(ctx, tmdbID, cand.IsSeries)
}

func (a *app) runKidsAgeScan(ctx context.Context) {
	a.resetKinopoiskRejectedKeys()
	defer func() {
		a.ageRatings.flush()
		a.ageRatings.mu.Lock()
		a.ageRatings.running = false
		a.ageRatings.currentTitle = ""
		a.ageRatings.scanPos = 0
		a.ageRatings.scanTotal = 0
		a.ageRatings.mu.Unlock()
	}()

	if k := a.kinoSource(); k != nil && k.ctx != nil {
		if err := k.fillExternalIDs(); err != nil && !errors.Is(err, errKinoBusy) {
			log.Printf("age ratings: id КиноПаб не дописаны: %s", safeError(err))
		}
		if err := k.fillAnimeMeta(); err != nil && !errors.Is(err, errKinoBusy) {
			log.Printf("age ratings: страны КиноПаб не дописаны: %s", safeError(err))
		}
	}

	cands := a.ageScanCandidates()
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
		cfgNow := a.currentConfig()
		kpConfigured := cfgNow.hasKinopoiskKey()
		if entry, ok := a.ageRatings.get(cand.Key); ok && !ageNeedsRussian(entry, true, kpConfigured) && entry.Status != "" {
			if entry.Status == ageStatusOK || entry.Status == ageStatusUnknown {
				continue
			}
		}
		now := time.Now()
		cfg := a.currentConfig()
		tmdbKey := strings.TrimSpace(cfg.TMDBAPIKey) != ""
		kpKey := cfg.hasKinopoiskKey()
		omdbKey := strings.TrimSpace(cfg.IMDbAPIKey) != ""
		a.ageRatings.mu.RLock()
		tmdbUntil := a.ageRatings.tmdbPaused
		omdbUntil := a.ageRatings.omdbPaused
		a.ageRatings.mu.RUnlock()
		kpUntil := a.kinopoiskResumeAt()
		canTMDB := tmdbKey && !tmdbRejected && !now.Before(tmdbUntil)
		canKP := kpKey && !kpRejected && kpUntil.IsZero()
		canOMDb := omdbKey && !omdbRejected && !now.Before(omdbUntil)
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
		kpAnswered := false
		current, hasCurrent := a.ageRatings.get(cand.Key)
		needTMDBCountry := hasCurrent && current.Source == "tmdb" && current.Country == "" && current.Status == ageStatusOK
		tmdbDone := a.tmdbIDs != nil && a.tmdbIDs.ageChecked(cand.Key) && !needTMDBCountry
		if canTMDB && !tmdbDone {
			age, country, ok, err := a.lookupTMDBAge(ctx, cand)
			switch {
			case err == nil && ok:
				a.storeTMDBAge(cand.Key, age, country)
				transientErrs = 0
				if strings.EqualFold(country, "RU") {
					continue
				}
			case errors.Is(err, errAgeRateLimit):
				a.ageRatings.mu.Lock()
				a.ageRatings.tmdbPaused = time.Now().Add(time.Minute)
				a.ageRatings.mu.Unlock()
				clean = false
			case errors.Is(err, errAgeAuth):
				tmdbRejected = true
				clean = false
				a.ageRatings.setError("TMDB отклонил ключ API, проверьте его в настройках")
			case err != nil && isHTTPStatus(err, http.StatusNotFound):
				// Нет карточки TMDB: российский рейтинг ещё можно взять с Кинопоиска.
			case err != nil:
				clean = false
				transientErrs++
			}
		} else if tmdbKey && !tmdbDone {
			clean = false
		}

		if current, ok := a.ageRatings.get(cand.Key); ok && ageIsRussian(current) {
			continue
		}

		if canKP {
			age, russian, ok, err := a.lookupKinopoiskAge(ctx, cand)
			switch {
			case err == nil && ok && russian:
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "kinopoisk", Country: "RU", Russian: true, RUChecked: true, Status: ageStatusOK, CheckedAt: time.Now()})
				transientErrs = 0
				continue
			case err == nil:
				kpAnswered = true
				if ok {
					if cur, exists := a.ageRatings.get(cand.Key); !exists || cur.Status != ageStatusOK {
						a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "kinopoisk", Country: "MPAA", Status: ageStatusOK, CheckedAt: time.Now()})
					}
				}
				transientErrs = 0
			case errors.Is(err, errAgeRateLimit):
				resume := a.kinopoiskResumeAt()
				a.ageRatings.mu.Lock()
				if !resume.IsZero() {
					a.ageRatings.kpPaused = resume
				} else {
					a.ageRatings.kpPaused = time.Now().Add(kinopoiskKeyPause)
				}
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

		if cur, exists := a.ageRatings.get(cand.Key); canOMDb && (!exists || cur.Status != ageStatusOK) {
			age, ok, err := a.lookupOMDbAge(ctx, cand)
			switch {
			case err == nil && ok:
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "omdb", Country: "US", Status: ageStatusOK, CheckedAt: time.Now()})
				transientErrs = 0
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
		} else if omdbKey && !canOMDb {
			if cur, exists := a.ageRatings.get(cand.Key); !exists || cur.Status != ageStatusOK {
				clean = false
			}
		}

		if transientErrs >= maxTransientAgeErrors {
			a.ageRatings.setError("сервисы возрастов не отвечают, проверка остановлена; запустите её позже")
			a.scheduleKidsResume(time.Now().Add(ageScanRetryDelay))
			return
		}
		if kpAnswered {
			a.markRUChecked(cand.Key)
		}
		if cur, exists := a.ageRatings.get(cand.Key); exists && cur.Status == ageStatusOK {
			if kpKey && !kpAnswered && !ageIsRussian(cur) {
				hadDeferred = true
			}
			continue
		}
		if clean && (!kpKey || kpAnswered) {
			a.ageRatings.set(cand.Key, ageRatingEntry{Age: 99, Source: "none", RUChecked: kpAnswered || !kpKey, Status: ageStatusUnknown, CheckedAt: time.Now()})
			transientErrs = 0
		} else {
			hadDeferred = true
		}
	}
	if hadDeferred {
		now := time.Now()
		cfg := a.currentConfig()
		a.ageRatings.mu.RLock()
		tmdbUntil, omdbUntil := a.ageRatings.tmdbPaused, a.ageRatings.omdbPaused
		a.ageRatings.mu.RUnlock()
		kpUntil := a.kinopoiskResumeAt()
		var nextAt time.Time
		for _, pair := range []struct {
			has   bool
			until time.Time
		}{
			{strings.TrimSpace(cfg.TMDBAPIKey) != "", tmdbUntil},
			{cfg.hasKinopoiskKey(), kpUntil},
			{strings.TrimSpace(cfg.IMDbAPIKey) != "", omdbUntil},
		} {
			if pair.has && now.Before(pair.until) && (nextAt.IsZero() || pair.until.Before(nextAt)) {
				nextAt = pair.until
			}
		}
		if nextAt.IsZero() {
			nextAt = time.Now().Add(ageScanRetryDelay)
		}
		a.scheduleKidsResume(nextAt)
	}
	log.Printf("kids age scan finished: %d candidates", len(cands))
}

func (a *app) handleKidsAPI(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, a.kidsStatus())
	case http.MethodPost:
		a.startKidsAgeScanNow()
		writeJSON(w, http.StatusOK, a.kidsStatus())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
