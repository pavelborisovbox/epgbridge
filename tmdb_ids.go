package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	tmdbMatchOK     = "ok"
	tmdbMatchNone   = "none"
	tmdbMatchUnsure = "unsure"
	tmdbPace        = 125 * time.Millisecond
)

type tmdbIDEntry struct {
	TMDBID      int       `json:"tmdbId,omitempty"`
	Status      string    `json:"status"`
	Fingerprint string    `json:"fingerprint"`
	AgeChecked  bool      `json:"ageChecked,omitempty"`
	CheckedAt   time.Time `json:"checkedAt"`
}

type kpIMDbEntry struct {
	IMDbID    string    `json:"imdbId,omitempty"`
	Year      string    `json:"year,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

type tmdbIDFile struct {
	Entries   map[string]tmdbIDEntry `json:"entries"`
	IMDb      map[string]tmdbIDEntry `json:"imdb"`
	Kinopoisk map[string]kpIMDbEntry `json:"kinopoisk"`
}

type tmdbIDStore struct {
	path string
	pace time.Duration

	mu        sync.RWMutex
	entries   map[string]tmdbIDEntry
	imdb      map[string]tmdbIDEntry
	kinopoisk map[string]kpIMDbEntry
	dirty     int

	runMu      sync.Mutex
	running    bool
	current    string
	done       int
	total      int
	matched    int
	missed     int
	paused     time.Time
	pauseDaily bool
	lastError  string
	needKey    bool
}

type tmdbCandidate struct {
	Key         string
	Name        string
	Year        string
	IMDbID      string
	KinopoiskID string
	Series      bool
	AllowTitle  bool
}

func newTMDBIDStore(dataDir string) *tmdbIDStore {
	s := &tmdbIDStore{
		path:      filepath.Join(dataDir, "tmdb-ids.json"),
		pace:      tmdbPace,
		entries:   map[string]tmdbIDEntry{},
		imdb:      map[string]tmdbIDEntry{},
		kinopoisk: map[string]kpIMDbEntry{},
	}
	s.load()
	return s
}

func (s *tmdbIDStore) load() {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var file tmdbIDFile
	if json.Unmarshal(raw, &file) != nil {
		return
	}
	if file.Entries != nil {
		s.entries = file.Entries
	}
	if file.IMDb != nil {
		s.imdb = file.IMDb
	}
	if file.Kinopoisk != nil {
		s.kinopoisk = file.Kinopoisk
	}
}

func (s *tmdbIDStore) saveLocked() error {
	raw, err := json.Marshal(tmdbIDFile{Entries: s.entries, IMDb: s.imdb, Kinopoisk: s.kinopoisk})
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *tmdbIDStore) flush() {
	s.mu.Lock()
	if s.dirty > 0 {
		_ = s.saveLocked()
		s.dirty = 0
	}
	s.mu.Unlock()
}

func tmdbCacheKey(series bool, id string) string {
	if series {
		return "series:" + id
	}
	return "movie:" + id
}

func tmdbFingerprint(c tmdbCandidate) string {
	return strings.Join([]string{normalizeTMDBTitle(c.Name), strings.TrimSpace(c.Year), normalizeIMDbID(c.IMDbID), tmdbExternalID(c.KinopoiskID)}, "|")
}

func tmdbExternalID(raw string) string {
	id := strings.TrimSpace(raw)
	if id == "" || id == "0" {
		return ""
	}
	return id
}

func (s *tmdbIDStore) matchedID(key string) (int, bool) {
	if s == nil {
		return 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	entry, ok := s.entries[key]
	if !ok || entry.Status != tmdbMatchOK || entry.TMDBID <= 0 {
		return 0, false
	}
	return entry.TMDBID, true
}

func (s *tmdbIDStore) ageChecked(key string) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.entries[key].AgeChecked
}

func (a *app) tmdbIDFor(series bool, id string) string {
	if a == nil || a.tmdbIDs == nil || id == "" {
		return ""
	}
	n, ok := a.tmdbIDs.matchedID(tmdbCacheKey(series, id))
	if !ok {
		return ""
	}
	return strconv.Itoa(n)
}

func attachTMDBFields(dst map[string]any, id string) {
	if id == "" || dst == nil {
		return
	}
	dst["tmdb"] = id
	dst["tmdb_id"] = id
}

func (a *app) startTMDBMatcher() {
	if a.tmdbIDs == nil {
		return
	}
	go a.tmdbMatchLoop()
}

func (a *app) tmdbMatchLoop() {
	a.runTMDBMatch(context.Background())
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		a.runTMDBMatch(context.Background())
	}
}

func (a *app) kickTMDBMatch() {
	if a.tmdbIDs == nil {
		return
	}
	go a.runTMDBMatch(context.Background())
}

func (s *tmdbIDStore) view() map[string]any {
	if s == nil {
		return map[string]any{"running": false}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return map[string]any{
		"running":     s.running,
		"current":     s.current,
		"done":        s.done,
		"total":       s.total,
		"matched":     s.matched,
		"missed":      s.missed,
		"needKey":     s.needKey,
		"paused":      !s.paused.IsZero() && time.Now().Before(s.paused),
		"pausedUntil": formatTime(s.paused),
		"pauseDaily":  s.pauseDaily && !s.paused.IsZero() && time.Now().Before(s.paused),
		"lastError":   s.lastError,
	}
}

func (a *app) runTMDBMatch(ctx context.Context) {
	s := a.tmdbIDs
	if s == nil {
		return
	}
	s.runMu.Lock()
	if s.running {
		s.runMu.Unlock()
		return
	}
	s.running = true
	s.runMu.Unlock()
	defer func() {
		s.flush()
		if a.ageRatings != nil {
			a.ageRatings.flush()
		}
		s.mu.Lock()
		s.running = false
		s.current = ""
		s.mu.Unlock()
	}()

	s.mu.Lock()
	s.current = "Готовлю список"
	s.done, s.total = 0, 0
	s.mu.Unlock()

	if k := a.kinoSource(); k != nil {
		if err := k.fillExternalIDs(); err != nil && !errors.Is(err, errKinoBusy) {
			log.Printf("tmdb: id КиноПаб не дописаны: %s", safeError(err))
		}
	}

	cfg := a.currentConfig()
	if strings.TrimSpace(cfg.TMDBAPIKey) == "" {
		s.mu.Lock()
		s.needKey = true
		s.lastError = "добавьте ключ TMDB в настройках"
		s.mu.Unlock()
		return
	}
	s.mu.Lock()
	s.needKey = false
	if time.Now().Before(s.paused) {
		s.mu.Unlock()
		return
	}
	s.lastError = ""
	s.pauseDaily = false
	s.mu.Unlock()

	cands := a.tmdbCandidates()
	s.mu.Lock()
	s.done, s.total, s.matched, s.missed = 0, len(cands), 0, 0
	s.mu.Unlock()

	for i, cand := range cands {
		if ctx.Err() != nil {
			return
		}
		s.mu.Lock()
		s.current = cand.Name
		s.done = i
		s.mu.Unlock()

		if a.tmdbEntryFresh(cand) {
			a.countTMDBProgress(cand)
			continue
		}
		if err := a.resolveTMDBCandidate(ctx, cand); err != nil {
			if errors.Is(err, errKinopoiskRateLimit) {
				s.mu.Lock()
				s.paused = time.Now().Add(12 * time.Hour)
				s.pauseDaily = true
				s.lastError = "Кинопоиск достиг дневного лимита, сопоставление продолжится позже"
				s.mu.Unlock()
				return
			}
			if errors.Is(err, errAgeRateLimit) {
				s.mu.Lock()
				s.paused = time.Now().Add(time.Minute)
				s.pauseDaily = false
				s.lastError = "TMDB временно ограничил запросы, сопоставление продолжится позже"
				s.mu.Unlock()
				return
			}
			if errors.Is(err, errAgeAuth) {
				s.mu.Lock()
				s.lastError = "TMDB отклонил ключ API, проверьте его в настройках"
				s.mu.Unlock()
				return
			}
			s.mu.Lock()
			s.lastError = safeError(err)
			s.mu.Unlock()
			return
		}
		a.countTMDBProgress(cand)
	}
	s.mu.Lock()
	s.done = len(cands)
	s.mu.Unlock()
}

func (a *app) countTMDBProgress(cand tmdbCandidate) {
	s := a.tmdbIDs
	s.mu.Lock()
	defer s.mu.Unlock()
	s.done++
	if entry, ok := s.entries[cand.Key]; ok && entry.Status == tmdbMatchOK && entry.TMDBID > 0 {
		s.matched++
	} else {
		s.missed++
	}
}

func (a *app) tmdbEntryFresh(cand tmdbCandidate) bool {
	s := a.tmdbIDs
	s.mu.RLock()
	entry, ok := s.entries[cand.Key]
	s.mu.RUnlock()
	if !ok || entry.Fingerprint != tmdbFingerprint(cand) {
		return false
	}
	if entry.Status == tmdbMatchOK && entry.TMDBID > 0 && !entry.AgeChecked {
		return false
	}
	return entry.Status != ""
}

func (a *app) tmdbCandidates() []tmdbCandidate {
	var out []tmdbCandidate
	seen := map[string]bool{}
	addMovie := func(item movie, allowTitle bool) {
		key := tmdbCacheKey(false, item.ID)
		if item.ID == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, tmdbCandidate{
			Key: key, Name: item.Name, Year: item.Year,
			IMDbID: item.IMDbID, KinopoiskID: tmdbExternalID(item.KinopoiskID),
			AllowTitle: allowTitle,
		})
	}
	addSeries := func(item series, allowTitle bool) {
		key := tmdbCacheKey(true, item.ID)
		if item.ID == "" || seen[key] {
			return
		}
		seen[key] = true
		name := item.Name
		if card := parseSeriesCard(item.Name); card.Title != "" {
			name = card.Title
		}
		out = append(out, tmdbCandidate{
			Key: key, Name: name, Year: item.Year,
			IMDbID: item.IMDbID, KinopoiskID: tmdbExternalID(item.KinopoiskID),
			Series: true, AllowTitle: allowTitle,
		})
	}

	a.vodMu.RLock()
	cat := a.visibleCatalogLocked()
	if cat != nil {
		for _, item := range cat.vodMovies() {
			addMovie(item, true)
		}
		for _, item := range cat.Grouped {
			addSeries(item, true)
		}
	}
	a.vodMu.RUnlock()
	if vod := a.uspehSource().snapshot().vod; vod != nil {
		for _, item := range vod.movies {
			addMovie(item, true)
		}
		for _, item := range vod.series {
			addSeries(item, true)
		}
	}
	if vod := a.kinoSource().snapshot().vod; vod != nil {
		for _, item := range vod.movies {
			addMovie(item, false)
		}
		for _, item := range vod.series {
			addSeries(item, false)
		}
	}
	return out
}

func (a *app) resolveTMDBCandidate(ctx context.Context, cand tmdbCandidate) error {
	imdbID := normalizeIMDbID(cand.IMDbID)
	if imdbID == "" && strings.TrimSpace(cand.KinopoiskID) != "" {
		found, err := a.imdbFromKinopoisk(ctx, cand)
		if err != nil {
			return err
		}
		imdbID = found
	}
	if imdbID != "" {
		if entry, ok := a.cachedIMDb(imdbID, cand.Series); ok {
			entry.Fingerprint = tmdbFingerprint(cand)
			return a.finishTMDBMatch(ctx, cand, entry)
		}
		id, status, err := a.findTMDBByIMDb(ctx, imdbID, cand.Series)
		if err != nil {
			return err
		}
		entry := tmdbIDEntry{TMDBID: id, Status: status, Fingerprint: tmdbFingerprint(cand), CheckedAt: time.Now()}
		a.storeIMDb(imdbID, cand.Series, entry)
		return a.finishTMDBMatch(ctx, cand, entry)
	}
	if !cand.AllowTitle {
		a.storeTMDBEntry(cand.Key, tmdbIDEntry{Status: tmdbMatchNone, Fingerprint: tmdbFingerprint(cand), CheckedAt: time.Now(), AgeChecked: true})
		return nil
	}
	id, status, err := a.searchTMDBTitle(ctx, cand)
	if err != nil {
		return err
	}
	return a.finishTMDBMatch(ctx, cand, tmdbIDEntry{TMDBID: id, Status: status, Fingerprint: tmdbFingerprint(cand), CheckedAt: time.Now()})
}

func (a *app) finishTMDBMatch(ctx context.Context, cand tmdbCandidate, entry tmdbIDEntry) error {
	if entry.Status == tmdbMatchOK && entry.TMDBID > 0 && !entry.AgeChecked {
		if err := a.saveTMDBAge(ctx, cand, entry.TMDBID); err != nil {
			return err
		}
		entry.AgeChecked = true
	}
	if entry.Status != tmdbMatchOK {
		entry.AgeChecked = true
		entry.TMDBID = 0
	}
	entry.CheckedAt = time.Now()
	a.storeTMDBEntry(cand.Key, entry)
	return nil
}

func (a *app) cachedIMDb(imdbID string, series bool) (tmdbIDEntry, bool) {
	key := tmdbCacheKey(series, imdbID)
	a.tmdbIDs.mu.RLock()
	defer a.tmdbIDs.mu.RUnlock()
	entry, ok := a.tmdbIDs.imdb[key]
	return entry, ok && entry.Status != ""
}

func (a *app) storeIMDb(imdbID string, series bool, entry tmdbIDEntry) {
	key := tmdbCacheKey(series, imdbID)
	s := a.tmdbIDs
	s.mu.Lock()
	s.imdb[key] = entry
	s.dirty++
	if s.dirty >= 20 {
		_ = s.saveLocked()
		s.dirty = 0
	}
	s.mu.Unlock()
}

func (a *app) storeTMDBEntry(key string, entry tmdbIDEntry) {
	s := a.tmdbIDs
	s.mu.Lock()
	s.entries[key] = entry
	s.dirty++
	if s.dirty >= 20 {
		_ = s.saveLocked()
		s.dirty = 0
	}
	s.mu.Unlock()
}

func (a *app) saveTMDBAge(ctx context.Context, cand tmdbCandidate, tmdbID int) error {
	if a.ageRatings != nil {
		if entry, ok := a.ageRatings.get(cand.Key); ok && entry.Status == ageStatusOK {
			return nil
		}
	}
	age, ok, err := a.fetchTMDBCertification(ctx, tmdbID, cand.Series)
	if err != nil {
		return err
	}
	if !ok || a.ageRatings == nil {
		return nil
	}
	a.ageRatings.set(cand.Key, ageRatingEntry{Age: age, Source: "tmdb", Status: ageStatusOK, CheckedAt: time.Now()})
	return nil
}

func (a *app) imdbFromKinopoisk(ctx context.Context, cand tmdbCandidate) (string, error) {
	kpID := strings.TrimSpace(cand.KinopoiskID)
	cfg := a.currentConfig()
	if kpID == "" || strings.TrimSpace(cfg.KinopoiskAPIKey) == "" {
		return "", nil
	}
	a.tmdbIDs.mu.RLock()
	cached, ok := a.tmdbIDs.kinopoisk[kpID]
	a.tmdbIDs.mu.RUnlock()
	if ok {
		if cached.Year != "" && cand.Year != "" && cached.Year != cand.Year {
			return "", nil
		}
		return normalizeIMDbID(cached.IMDbID), nil
	}
	base := strings.TrimRight(firstNonEmpty(cfg.KinopoiskBaseURL, defaultKinopoiskBaseURL), "/")
	var film struct {
		IMDbID string `json:"imdbId"`
		Year   any    `json:"year"`
		Type   string `json:"type"`
		Serial *bool  `json:"serial"`
	}
	if err := a.ageHTTPGet(ctx, base+"/api/v2.2/films/"+url.PathEscape(kpID), map[string]string{
		"X-API-KEY": cfg.KinopoiskAPIKey,
	}, &film); err != nil {
		if errors.Is(err, errAgeRateLimit) {
			return "", errKinopoiskRateLimit
		}
		return "", err
	}
	year := kinopoiskYear(film.Year)
	entry := kpIMDbEntry{Year: year, CheckedAt: time.Now()}
	if year != "" && cand.Year != "" && year != cand.Year {
		a.storeKinopoisk(kpID, entry)
		return "", nil
	}
	if !kinopoiskTypeFits(film.Type, film.Serial, cand.Series) {
		a.storeKinopoisk(kpID, entry)
		return "", nil
	}
	entry.IMDbID = normalizeIMDbID(film.IMDbID)
	a.storeKinopoisk(kpID, entry)
	return entry.IMDbID, nil
}

func (a *app) storeKinopoisk(id string, entry kpIMDbEntry) {
	s := a.tmdbIDs
	s.mu.Lock()
	s.kinopoisk[id] = entry
	s.dirty++
	_ = s.saveLocked()
	s.dirty = 0
	s.mu.Unlock()
}

func kinopoiskYear(raw any) string {
	switch v := raw.(type) {
	case float64:
		if v > 0 {
			return strconv.Itoa(int(v))
		}
	case string:
		return strings.TrimSpace(v)
	case json.Number:
		return v.String()
	}
	return ""
}

func kinopoiskTypeFits(kind string, serial *bool, series bool) bool {
	kind = strings.ToUpper(strings.TrimSpace(kind))
	if kind == "" && serial == nil {
		return true
	}
	isSeries := kind == "TV_SERIES" || kind == "MINI_SERIES" || kind == "TV_SHOW" || (serial != nil && *serial)
	isFilm := kind == "FILM" || kind == "VIDEO" || (serial != nil && !*serial && kind == "")
	if series {
		return isSeries || (!isFilm && kind == "")
	}
	return !isSeries
}

func (a *app) findTMDBByIMDb(ctx context.Context, imdbID string, series bool) (int, string, error) {
	cfg := a.currentConfig()
	base := strings.TrimRight(firstNonEmpty(cfg.TMDBBaseURL, defaultTMDBAgeBaseURL), "/")
	u, headers := tmdbRequestAuth(base+"/find/"+url.PathEscape(imdbID)+"?external_source=imdb_id", cfg.TMDBAPIKey)
	var resp struct {
		MovieResults []struct {
			ID int `json:"id"`
		} `json:"movie_results"`
		TVResults []struct {
			ID int `json:"id"`
		} `json:"tv_results"`
	}
	if err := a.tmdbGET(ctx, u, headers, &resp); err != nil {
		return 0, "", err
	}
	if len(resp.MovieResults) > 0 && len(resp.TVResults) > 0 {
		return 0, tmdbMatchUnsure, nil
	}
	results := resp.MovieResults
	if series {
		results = resp.TVResults
	}
	if len(results) == 0 {
		return 0, tmdbMatchNone, nil
	}
	if len(results) != 1 || results[0].ID <= 0 {
		return 0, tmdbMatchUnsure, nil
	}
	return results[0].ID, tmdbMatchOK, nil
}

type tmdbSearchHit struct {
	ID            int    `json:"id"`
	Title         string `json:"title"`
	Name          string `json:"name"`
	OriginalTitle string `json:"original_title"`
	OriginalName  string `json:"original_name"`
	ReleaseDate   string `json:"release_date"`
	FirstAirDate  string `json:"first_air_date"`
}

func (h tmdbSearchHit) titles() []string {
	return []string{h.Title, h.Name, h.OriginalTitle, h.OriginalName}
}

func (h tmdbSearchHit) year() string {
	date := h.ReleaseDate
	if date == "" {
		date = h.FirstAirDate
	}
	if len(date) >= 4 {
		return date[:4]
	}
	return ""
}

func (a *app) searchTMDBTitle(ctx context.Context, cand tmdbCandidate) (int, string, error) {
	year := strings.TrimSpace(cand.Year)
	if len(year) != 4 {
		return 0, tmdbMatchNone, nil
	}
	queries := splitSearchTitles(cand.Name)
	if len(queries) == 0 {
		return 0, tmdbMatchNone, nil
	}
	found := map[int]bool{}
	for _, query := range queries {
		hits, err := a.tmdbSearch(ctx, cand.Series, query, year)
		if err != nil {
			return 0, "", err
		}
		ids := confidentTMDBHits(hits, query, year)
		if len(ids) > 1 {
			return 0, tmdbMatchUnsure, nil
		}
		for _, id := range ids {
			found[id] = true
		}
	}
	if len(found) == 0 {
		return 0, tmdbMatchNone, nil
	}
	if len(found) != 1 {
		return 0, tmdbMatchUnsure, nil
	}
	var id int
	for n := range found {
		id = n
	}
	ok, err := a.confirmTMDBTitle(ctx, cand, id)
	if err != nil {
		return 0, "", err
	}
	if !ok {
		return 0, tmdbMatchUnsure, nil
	}
	return id, tmdbMatchOK, nil
}

func confidentTMDBHits(hits []tmdbSearchHit, query, year string) []int {
	want := normalizeTMDBTitle(query)
	var ids []int
	seen := map[int]bool{}
	for _, hit := range hits {
		if hit.ID <= 0 || hit.year() != year || seen[hit.ID] {
			continue
		}
		matched := false
		for _, title := range hit.titles() {
			if normalizeTMDBTitle(title) == want && want != "" {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		seen[hit.ID] = true
		ids = append(ids, hit.ID)
	}
	return ids
}

func (a *app) tmdbSearch(ctx context.Context, series bool, query, year string) ([]tmdbSearchHit, error) {
	cfg := a.currentConfig()
	base := strings.TrimRight(firstNonEmpty(cfg.TMDBBaseURL, defaultTMDBAgeBaseURL), "/")
	path := "/search/movie"
	if series {
		path = "/search/tv"
	}
	q := url.Values{}
	q.Set("query", query)
	q.Set("language", "ru-RU")
	if series {
		q.Set("first_air_date_year", year)
	} else {
		q.Set("year", year)
	}
	u, headers := tmdbRequestAuth(base+path+"?"+q.Encode(), cfg.TMDBAPIKey)
	var resp struct {
		Results []tmdbSearchHit `json:"results"`
	}
	if err := a.tmdbGET(ctx, u, headers, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

func (a *app) confirmTMDBTitle(ctx context.Context, cand tmdbCandidate, id int) (bool, error) {
	cfg := a.currentConfig()
	base := strings.TrimRight(firstNonEmpty(cfg.TMDBBaseURL, defaultTMDBAgeBaseURL), "/")
	path := fmt.Sprintf("/movie/%d", id)
	if cand.Series {
		path = fmt.Sprintf("/tv/%d", id)
	}
	u, headers := tmdbRequestAuth(base+path+"?language=ru-RU", cfg.TMDBAPIKey)
	var hit tmdbSearchHit
	if err := a.tmdbGET(ctx, u, headers, &hit); err != nil {
		return false, err
	}
	if hit.year() != strings.TrimSpace(cand.Year) {
		return false, nil
	}
	for _, query := range splitSearchTitles(cand.Name) {
		want := normalizeTMDBTitle(query)
		for _, title := range hit.titles() {
			if want != "" && normalizeTMDBTitle(title) == want {
				return true, nil
			}
		}
	}
	return false, nil
}

func (a *app) fetchTMDBCertification(ctx context.Context, tmdbID int, series bool) (int, bool, error) {
	cfg := a.currentConfig()
	key := strings.TrimSpace(cfg.TMDBAPIKey)
	if key == "" || tmdbID <= 0 {
		return 0, false, nil
	}
	base := strings.TrimRight(firstNonEmpty(cfg.TMDBBaseURL, defaultTMDBAgeBaseURL), "/")
	if series {
		u, headers := tmdbRequestAuth(fmt.Sprintf("%s/tv/%d/content_ratings", base, tmdbID), key)
		var resp struct {
			Results []struct {
				ISO    string `json:"iso_3166_1"`
				Rating string `json:"rating"`
			} `json:"results"`
		}
		if err := a.tmdbGET(ctx, u, headers, &resp); err != nil {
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
	if err := a.tmdbGET(ctx, u, headers, &resp); err != nil {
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

func (a *app) tmdbGET(ctx context.Context, rawURL string, headers map[string]string, out any) error {
	if a.tmdbIDs != nil && a.tmdbIDs.pace > 0 {
		timer := time.NewTimer(a.tmdbIDs.pace)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return a.ageHTTPGet(ctx, rawURL, headers, out)
}

func normalizeTMDBTitle(title string) string {
	title = strings.ToLower(strings.TrimSpace(title))
	title = strings.ReplaceAll(title, "ё", "е")
	var b strings.Builder
	prevSpace := false
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
			continue
		}
		if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

var (
	errKinoBusy           = errors.New("кинопаб занят")
	errKinopoiskRateLimit = errors.New("kinopoisk daily rate limit reached")
)

func (k *kinoClient) fillExternalIDs() error {
	if k == nil {
		return nil
	}
	k.mu.Lock()
	if k.externalIDs || k.data.vod == nil {
		k.mu.Unlock()
		return nil
	}
	if k.updating || k.ctx.Err() != nil {
		k.mu.Unlock()
		return errKinoBusy
	}
	k.updating = true
	k.jobStage, k.jobDetail, k.jobDone, k.jobTotal = "Дописываю id", "", 1, 20
	v := k.data.vod.clone()
	progress := make(map[string]kinoState, len(k.progress))
	for kind, st := range k.progress {
		progress[kind] = st
	}
	k.mu.Unlock()

	err := k.walkExternalIDs(v)
	k.mu.Lock()
	k.updating = false
	k.jobStage, k.jobDetail, k.jobDone, k.jobTotal = "", "", 0, 0
	if err == nil {
		k.externalIDs = true
	}
	k.mu.Unlock()
	if err != nil {
		return err
	}
	k.publishAndSave(v, progress)
	log.Printf("kinopub: дописаны внешние id (%d фильмов, %d сериалов)", len(v.movies), len(v.series))
	return nil
}

func (k *kinoClient) walkExternalIDs(v *kinoVOD) error {
	for _, kind := range kinoMovieTypes {
		if err := k.walkExternalKind(v, kind, true); err != nil {
			return err
		}
	}
	for _, kind := range kinoShowTypes {
		if err := k.walkExternalKind(v, kind, false); err != nil {
			return err
		}
	}
	return nil
}

func (k *kinoClient) walkExternalKind(v *kinoVOD, kind string, movies bool) error {
	for page := 1; ; page++ {
		var result kinoPage
		path := fmt.Sprintf("/v1/items?type=%s&page=%d", url.QueryEscape(kind), page)
		if err := k.get(path, &result); err != nil {
			return err
		}
		if result.Items == nil {
			return errors.New("видеотека: в ответе нет списка")
		}
		for _, item := range result.Items {
			v.patchExternalIDs(item, movies)
		}
		k.setKindProgress("Дописываю id", kind, page, kinoPageTotal(result, page))
		if doneKinoPage(result, page) || page >= kinoMaxPages || len(result.Items) == 0 {
			return nil
		}
		select {
		case <-k.ctx.Done():
			return k.ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func (v *kinoVOD) patchExternalIDs(item kinoItem, movies bool) {
	if v == nil || item.ID == "" {
		return
	}
	native := item.ID.String()
	kp := tmdbExternalID(item.KinopoiskID.String())
	imdb := normalizeIMDbID(item.IMDbID.String())
	if movies {
		id := kinoID("movie", native)
		cur, ok := v.byID[id]
		if !ok {
			return
		}
		if kp != "" {
			cur.KinopoiskID = kp
		}
		if imdb != "" {
			cur.IMDbID = imdb
		}
		v.byID[id] = cur
		for i := range v.movies {
			if v.movies[i].ID == id {
				v.movies[i] = cur
				break
			}
		}
		return
	}
	id := kinoID("series", native)
	cur, ok := v.shows[id]
	if !ok {
		return
	}
	if kp != "" {
		cur.KinopoiskID = kp
	}
	if imdb != "" {
		cur.IMDbID = imdb
	}
	v.shows[id] = cur
	for i := range v.series {
		if v.series[i].ID == id {
			v.series[i] = cur
			break
		}
	}
}
