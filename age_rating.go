package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
)

var errAgeRateLimit = errors.New("api daily rate limit reached")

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

	mu         sync.RWMutex
	entries    map[string]ageRatingEntry
	running    bool
	kpPaused   time.Time
	omdbPaused time.Time
	lastError  string
	dirty      int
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
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var m map[string]ageRatingEntry
	if json.Unmarshal(raw, &m) == nil && m != nil {
		s.mu.Lock()
		s.entries = m
		s.mu.Unlock()
	}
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

func (a *app) lookupKinopoiskAge(ctx context.Context, cand ageRatingCandidate) (int, bool, error) {
	cfg := a.currentConfig()
	if strings.TrimSpace(cfg.KinopoiskAPIKey) == "" {
		return 0, false, nil
	}
	kpID := strings.TrimSpace(cand.KinopoiskID)
	if kpID == "" {
		// Search by title + year
		base := strings.TrimRight(firstNonEmpty(cfg.KinopoiskBaseURL, defaultKinopoiskBaseURL), "/")
		q := url.Values{}
		q.Set("keyword", cand.Name)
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
		q.Set("t", cand.Name)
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
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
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
	kpPaused, omdbPaused := false, false
	lastErr := ""
	now := time.Now()
	if a.ageRatings != nil {
		a.ageRatings.mu.RLock()
		running = a.ageRatings.running
		kpPaused = now.Before(a.ageRatings.kpPaused)
		omdbPaused = now.Before(a.ageRatings.omdbPaused)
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
	return map[string]any{
		"candidates": len(cands),
		"checked":    checked,
		"passed":     passed,
		"pending":    pending,
		"running":    running,
		"kpPaused":   kpPaused,
		"omdbPaused": omdbPaused,
		"lastError":  lastErr,
		"maxAge":     maxAge,
	}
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
	a.ageRatings.running = true
	a.ageRatings.lastError = ""
	a.ageRatings.mu.Unlock()

	go a.runKidsAgeScan(context.Background())
	return true
}

func (a *app) runKidsAgeScan(ctx context.Context) {
	defer func() {
		a.ageRatings.flush()
		a.ageRatings.mu.Lock()
		a.ageRatings.running = false
		a.ageRatings.mu.Unlock()
	}()

	cands := a.kidsCandidates()
	for _, cand := range cands {
		if ctx.Err() != nil {
			return
		}
		if _, ok := a.ageRatings.get(cand.Key); ok {
			continue
		}
		now := time.Now()
		cfg := a.currentConfig()
		a.ageRatings.mu.RLock()
		canKP := strings.TrimSpace(cfg.KinopoiskAPIKey) != "" && !now.Before(a.ageRatings.kpPaused)
		canOMDb := strings.TrimSpace(cfg.IMDbAPIKey) != "" && !now.Before(a.ageRatings.omdbPaused)
		a.ageRatings.mu.RUnlock()
		if !canKP && !canOMDb {
			a.ageRatings.mu.Lock()
			if strings.TrimSpace(cfg.KinopoiskAPIKey) == "" && strings.TrimSpace(cfg.IMDbAPIKey) == "" {
				a.ageRatings.lastError = "добавьте ключ Кинопоиска или OMDb в настройках"
			} else {
				a.ageRatings.lastError = "достигнут дневной лимит API, проверка продолжится позже"
			}
			a.ageRatings.mu.Unlock()
			return
		}

		if canKP {
			age, ok, err := a.lookupKinopoiskAge(ctx, cand)
			if errors.Is(err, errAgeRateLimit) {
				a.ageRatings.mu.Lock()
				a.ageRatings.kpPaused = time.Now().Add(12 * time.Hour)
				a.ageRatings.mu.Unlock()
				canKP = false
			} else if err == nil && ok {
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "kinopoisk", Status: ageStatusOK, CheckedAt: time.Now()})
				continue
			}
		}

		if canOMDb {
			age, ok, err := a.lookupOMDbAge(ctx, cand)
			if errors.Is(err, errAgeRateLimit) {
				a.ageRatings.mu.Lock()
				a.ageRatings.omdbPaused = time.Now().Add(12 * time.Hour)
				a.ageRatings.mu.Unlock()
				continue
			} else if err == nil && ok {
				a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "omdb", Status: ageStatusOK, CheckedAt: time.Now()})
				continue
			}
		}

		if canKP || canOMDb {
			a.ageRatings.set(cand.Key, ageRatingEntry{Age: 99, Source: "none", Status: ageStatusUnknown, CheckedAt: time.Now()})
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
