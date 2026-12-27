package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	kinoName = "КиноПаб"
	// Series IDs stay inside 1<<36 plus 34 hash bits so a 5-digit episode
	// suffix still fits in a JSON integer. Movies and live use 1<<49 / 1<<50.
	kinoSeriesBase = 1 << 36
	kinoMaxPages   = 10000
	kinoMovieBit   = 1 << 49
	kinoLiveBit    = 1 << 50
)

func normalizeKinoURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(raw, "?#") || strings.Trim(u.EscapedPath(), "/") != "" || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("укажите HTTPS-адрес API КиноПаб без пути, параметров и данных доступа")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errors.New("некорректный порт API КиноПаб")
		}
	}
	return "https://" + strings.TrimSuffix(strings.ToLower(u.Host), ":443"), nil
}

var (
	errKinoAccess  = errors.New("доступ отклонён, проверьте подписку КиноПаб")
	errKinoRetry   = errors.New("API КиноПаб временно недоступен")
	errKinoNetwork = errors.New("сеть КиноПаб недоступна")
	errKinoPending = errors.New("authorization_pending")
	kinoMovieTypes = []string{"movie", "documovie"}
	kinoShowTypes  = []string{"serial", "docuserial"}
)

type kinoAuthState struct {
	mu       sync.Mutex
	client   *kinoClient
	lastPoll time.Time
}

type kinoClient struct {
	origin       string
	clientID     string
	clientSecret string
	api          *http.Client
	media        *http.Client
	ctx          context.Context
	stop         context.CancelFunc
	catalogEvery time.Duration
	freshEvery   time.Duration
	cachePath    string
	externalIDs  bool
	animeMeta    bool
	autoFresh    func() bool
	persist      func(access, refresh string, expiry time.Time)

	mu        sync.RWMutex
	access    string
	refresh   string
	expiry    time.Time
	data      kinoData
	progress  map[string]kinoState
	updating  bool
	jobStage  string
	jobDetail string
	jobDone   int
	jobTotal  int
	lastErr   string
	nextVOD   time.Time
	nextFull  time.Time
	lastFull  time.Time
	lastFresh time.Time
	vodAt     time.Time
	links     uspehLinks
	shows     map[string]seriesDetails
	device    kinoDeviceAuth
}

type kinoDeviceAuth struct {
	Code      string
	UserCode  string
	URI       string
	Interval  time.Duration
	Expires   time.Time
	Pending   bool
	LastError string
}

type kinoData struct {
	groups   []category
	channels []kinoChannel
	live     map[string]string
	vod      *kinoVOD
}

type kinoChannel struct {
	ID    flexString
	Name  string
	Logo  string
	Group string
}

type kinoVOD struct {
	movies      []movie
	freshMovies []movie
	popMovies   []movie
	byID        map[string]movie
	native      map[string]string
	series      []series
	freshSeries []series
	popSeries   []series
	shows       map[string]series
	showIDs     map[string]string
	topIDs      map[string][]string
	topAt       time.Time
	movieCats   []category
	seriesCats  []category
}

// kinoTypeNames maps KinoPub item types to Xtream categories. Each item sits in
// one category, its own content type, so the list stays short and Lume can
// browse it without duplicating 40 thousand entries.
var kinoTypeNames = map[string]string{
	"movie":      "Фильмы",
	"3d":         "3D",
	"concert":    "Концерты",
	"documovie":  "Документальные фильмы",
	"serial":     "Сериалы",
	"docuserial": "Документальные сериалы",
	"tvshow":     "ТВ-шоу",
}

type kinoItem struct {
	ID              flexString   `json:"id"`
	Title           string       `json:"title"`
	Type            string       `json:"type"`
	Subtype         string       `json:"subtype"`
	Year            flexString   `json:"year"`
	Plot            string       `json:"plot"`
	Cast            string       `json:"cast"`
	Director        string       `json:"director"`
	Duration        kinoDuration `json:"duration"`
	Rating          flexString   `json:"rating"`
	KinopoiskID     flexString   `json:"kinopoisk"`
	IMDbID          flexString   `json:"imdb"`
	KinopoiskRating flexString   `json:"kinopoisk_rating"`
	IMDbRating      flexString   `json:"imdb_rating"`
	Genres          []kinoNamed  `json:"genres"`
	Countries       []kinoNamed  `json:"countries"`
	Posters         kinoPosters  `json:"posters"`
	Trailer         kinoTrailer  `json:"trailer"`
	Videos          []kinoVideo  `json:"videos"`
	Seasons         []kinoSeason `json:"seasons"`
}

type kinoNamed struct {
	Title string `json:"title"`
}

type kinoPosters struct {
	Small  string `json:"small"`
	Medium string `json:"medium"`
	Big    string `json:"big"`
}

type kinoTrailer struct {
	URL string `json:"url"`
}

type kinoDuration struct {
	Average int
	Total   int
}

type kinoSeason struct {
	Number   flexString  `json:"number"`
	Title    string      `json:"title"`
	Episodes []kinoVideo `json:"episodes"`
}

type kinoVideo struct {
	ID        flexString `json:"id"`
	Title     string     `json:"title"`
	Thumbnail string     `json:"thumbnail"`
	Duration  flexString `json:"duration"`
	Number    flexString `json:"number"`
	Files     []kinoFile `json:"files"`
}

type kinoFile struct {
	W       int             `json:"w"`
	H       int             `json:"h"`
	Quality string          `json:"quality"`
	URL     json.RawMessage `json:"url"`
	URLs    json.RawMessage `json:"urls"`
}

type kinoPage struct {
	Items      []kinoItem `json:"items"`
	Pagination struct {
		// Total is the number of pages, not items; TotalItems counts records.
		Total      flexString `json:"total"`
		Current    flexString `json:"current"`
		PerPage    flexString `json:"perpage"`
		TotalItems flexString `json:"total_items"`
	} `json:"pagination"`
	Status flexString `json:"status"`
	Error  string     `json:"error"`
}

func (d *kinoDuration) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return nil
	}
	if data[0] == '{' {
		var raw struct {
			Average flexString `json:"average"`
			Total   flexString `json:"total"`
		}
		if err := json.Unmarshal(data, &raw); err != nil {
			return err
		}
		d.Average = atoiDefault(raw.Average.String())
		d.Total = atoiDefault(raw.Total.String())
		return nil
	}
	var n flexString
	if err := n.UnmarshalJSON(data); err != nil {
		return err
	}
	d.Total = atoiDefault(n.String())
	d.Average = d.Total
	return nil
}

func kinoID(kind, key string) string {
	sum := sha256.Sum256([]byte("kinopub:" + kind + ":" + key))
	n := binary.BigEndian.Uint64(sum[:])
	switch kind {
	case "series":
		return strconv.FormatUint(kinoSeriesBase|(n>>30), 10)
	case "live", "group":
		return strconv.FormatUint(kinoLiveBit|(n>>15), 10)
	default:
		return strconv.FormatUint(kinoMovieBit|(n>>15), 10)
	}
}

func isKinoPlayback(kind, id string) bool {
	if kind == "kinopub" {
		return true
	}
	n := atoiDefault(id)
	switch kind {
	case "live":
		return n >= kinoLiveBit && n < 1<<51
	case "movie":
		return n >= kinoMovieBit && n < 1<<50
	case "series":
		if len(id) <= 5 {
			return false
		}
		show := atoiDefault(id[:len(id)-5])
		return show >= kinoSeriesBase && show < kinoSeriesBase+(1<<34)
	}
	return false
}

func kinoEpisodeID(seriesID string, season, episode int) string {
	if season < 1 {
		season = 1
	}
	if episode < 1 {
		episode = 1
	}
	if season > 99 {
		season = 99
	}
	if episode > 999 {
		episode = 999
	}
	return fmt.Sprintf("%s%02d%03d", seriesID, season, episode)
}

func parseKinoEpisode(id string) (seriesID string, season, episode int, ok bool) {
	if len(id) <= 5 {
		return "", 0, 0, false
	}
	seriesID = id[:len(id)-5]
	n := atoiDefault(id[len(id)-5:])
	season, episode = n/1000, n%1000
	if season < 1 || episode < 1 {
		return "", 0, 0, false
	}
	return seriesID, season, episode, true
}

func (a *app) configureKinoLocked() {
	id, secret := a.cfg.KinoClientID, a.cfg.KinoClientSecret
	access, refresh := a.cfg.KinoAccess, a.cfg.KinoRefresh
	origin := a.cfg.KinoURL
	var cached kinoData
	var shows map[string]seriesDetails
	if old := a.kino; old != nil {
		if id == old.clientID && secret == old.clientSecret && origin == old.origin {
			if a.cfg.KinoDisabled {
				old.stop()
				return
			}
			if old.ctx.Err() == nil && access == old.token() {
				return
			}
			cached = old.snapshot()
			shows = old.cachedShows()
		}
		old.stop()
		a.kino = nil
	}
	if a.cfg.KinoDisabled || origin == "" || id == "" || secret == "" || access == "" || a.client == nil {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	media := newUspehMediaClient()
	k := &kinoClient{
		origin: origin, clientID: id, clientSecret: secret,
		access: access, refresh: refresh, expiry: a.cfg.KinoExpiry,
		ctx: ctx, stop: stop, data: cached, shows: shows,
		catalogEvery: a.cfg.CatalogRefreshEvery,
		freshEvery:   a.cfg.KinoFreshEvery,
		cachePath:    filepath.Join(a.cfg.DataDir, "kinopub.json"),
		autoFresh: func() bool {
			a.cfgMu.RLock()
			defer a.cfgMu.RUnlock()
			return a.cfg.KinoAutoFresh
		},
		api: &http.Client{
			Transport: media.Transport, Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		media: media,
		persist: func(access, refresh string, expiry time.Time) {
			a.cfgMu.Lock()
			a.cfg.KinoAccess, a.cfg.KinoRefresh, a.cfg.KinoExpiry = access, refresh, expiry
			cfg := a.cfg
			a.cfgMu.Unlock()
			_ = a.saveLocalSettings(cfg)
		},
	}
	if k.data.vod == nil {
		k.loadCache()
	}
	a.kino = k
	go func() {
		defer k.media.CloseIdleConnections()
		tick := time.NewTicker(10 * time.Minute)
		defer tick.Stop()
		k.notify()
		k.refreshCatalog(false)
		if err := k.fillAnimeMeta(); err != nil && !errors.Is(err, errKinoBusy) {
			log.Printf("kinopub: страны не дописаны: %s", err)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				k.refreshCatalog(false)
				if err := k.fillAnimeMeta(); err != nil && !errors.Is(err, errKinoBusy) {
					log.Printf("kinopub: страны не дописаны: %s", err)
				}
			}
		}
	}()
}

func (a *app) kinoSource() *kinoClient {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	if a.cfg.KinoDisabled {
		return nil
	}
	return a.kino
}

func (k *kinoClient) token() string {
	if k == nil {
		return ""
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.access
}

func (k *kinoClient) snapshot() kinoData {
	if k == nil {
		return kinoData{}
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.data
}

func (k *kinoClient) cachedShows() map[string]seriesDetails {
	if k == nil {
		return nil
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	if len(k.shows) == 0 {
		return nil
	}
	out := make(map[string]seriesDetails, len(k.shows))
	for id, details := range k.shows {
		out[id] = details
	}
	return out
}

func (k *kinoClient) categoryCount() int {
	if k == nil {
		return 0
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	if v := k.data.vod; v != nil {
		return len(v.movieCats) + len(v.seriesCats)
	}
	return 0
}

func (k *kinoClient) status() (int, int, bool, map[string]any) {
	if k == nil {
		return 0, 0, false, nil
	}
	k.mu.RLock()
	var movies, shows int
	if v := k.data.vod; v != nil {
		movies, shows = len(v.movies), len(v.series)
	}
	updated := k.lastFull
	if k.lastFresh.After(updated) {
		updated = k.lastFresh
	}
	nextFull, nextFresh := k.nextFull, k.nextVOD
	channels, updating, lastErr := len(k.data.channels), k.updating, k.lastErr
	stage, detail, done, total := k.jobStage, k.jobDetail, k.jobDone, k.jobTotal
	k.mu.RUnlock()
	next := nextFull
	if k.autoFresh != nil && k.autoFresh() && !nextFresh.IsZero() && (next.IsZero() || nextFresh.Before(next)) {
		next = nextFresh
	}
	return movies, shows, updating, map[string]any{
		"channels": channels, "movies": movies, "series": shows,
		"updating": updating, "error": lastErr,
		"stage": stage, "detail": detail, "percent": progressPercent(done, total),
		"updatedAt": formatTime(updated), "nextAt": formatTime(next),
	}
}

func progressPercent(done, total int) int {
	if total <= 0 {
		return 0
	}
	percent := done * 100 / total
	if percent < 0 {
		return 0
	}
	if percent > 100 {
		return 100
	}
	return percent
}

func (k *kinoClient) setProgress(stage, detail string, done, total int) {
	if k == nil {
		return
	}
	k.mu.Lock()
	k.jobStage, k.jobDetail, k.jobDone, k.jobTotal = stage, detail, done, total
	k.mu.Unlock()
}

func (k *kinoClient) clearProgress() {
	if k == nil {
		return
	}
	k.mu.Lock()
	k.jobStage, k.jobDetail, k.jobDone, k.jobTotal = "", "", 0, 0
	k.mu.Unlock()
}

func kinoKindLabel(kind string) string {
	switch kind {
	case "movie":
		return "фильмы"
	case "documovie":
		return "документальные фильмы"
	case "serial":
		return "сериалы"
	case "docuserial":
		return "документальные сериалы"
	default:
		return kind
	}
}

func kinoKinds() []string {
	return append(append([]string{}, kinoMovieTypes...), kinoShowTypes...)
}

func kinoKindIndex(kind string) (int, int) {
	kinds := kinoKinds()
	for i, item := range kinds {
		if item == kind {
			return i, len(kinds)
		}
	}
	return 0, len(kinds)
}

func kinoPageTotal(result kinoPage, page int) int {
	pages := atoiDefault(result.Pagination.Total.String())
	per := atoiDefault(result.Pagination.PerPage.String())
	totalItems := atoiDefault(result.Pagination.TotalItems.String())
	if totalItems > 0 && per > 0 {
		pages = (totalItems + per - 1) / per
	}
	if pages < page {
		return page
	}
	return pages
}

func (k *kinoClient) setKindProgress(stage, kind string, page, pages int) {
	index, count := kinoKindIndex(kind)
	if pages < 1 {
		pages = page
	}
	if page > pages {
		page = pages
	}
	detail := fmt.Sprintf("%s · стр. %d", kinoKindLabel(kind), page)
	if pages > 1 {
		detail = fmt.Sprintf("%s · стр. %d из %d", kinoKindLabel(kind), page, pages)
	}
	done := index*1000 + page*1000/pages
	k.setProgress(stage, detail, done, count*1000)
}

func (k *kinoClient) authView() map[string]any {
	if k == nil {
		return map[string]any{"pending": false}
	}
	k.mu.RLock()
	defer k.mu.RUnlock()
	return map[string]any{
		"pending":  k.device.Pending,
		"userCode": k.device.UserCode,
		"uri":      k.device.URI,
		"error":    k.device.LastError,
	}
}

func (k *kinoClient) catalogInterval() time.Duration {
	if k.catalogEvery > 0 {
		return k.catalogEvery
	}
	return 12 * time.Hour
}

func (k *kinoClient) freshInterval() time.Duration {
	if k.freshEvery > 0 {
		return k.freshEvery
	}
	return 12 * time.Hour
}

func (k *kinoClient) refreshCatalog(force bool) {
	k.mu.Lock()
	if k.updating || k.ctx.Err() != nil {
		k.mu.Unlock()
		return
	}
	k.updating = true
	k.lastErr = ""
	k.jobStage, k.jobDetail, k.jobDone, k.jobTotal = "Читаю каналы", "", 1, 20
	now := time.Now()
	hasCatalog := k.data.vod != nil && (len(k.data.vod.movies) > 0 || len(k.data.vod.series) > 0)
	wantFull := force || !hasCatalog || k.nextFull.IsZero() || !now.Before(k.nextFull)
	wantFresh := !wantFull && k.autoFresh != nil && k.autoFresh() && (k.nextVOD.IsZero() || !now.Before(k.nextVOD))
	hasChannels := len(k.data.channels) > 0
	k.mu.Unlock()

	var err error
	var chErr error
	if wantFull || !hasChannels {
		var next kinoData
		next, chErr = k.channels()
		if chErr == nil {
			k.mu.Lock()
			next.vod = k.data.vod
			k.data = next
			k.mu.Unlock()
		} else if errors.Is(chErr, errKinoAccess) {
			err = chErr
		}
	}
	if err == nil {
		k.setProgress("Обновляю подборки", "Новинки и популярное", 2, 20)
		if topErr := k.refreshTop(force || wantFull); topErr != nil {
			log.Printf("kinopub: топ-подборки не обновлены: %s", topErr)
			if errors.Is(topErr, errKinoAccess) {
				err = topErr
			}
		}
	}
	if err == nil && (wantFull || wantFresh) {
		var v *kinoVOD
		if wantFull {
			v, err = k.videos()
		} else {
			v, err = k.syncFreshAll()
		}
		if err == nil {
			k.mu.Lock()
			k.data.vod = v
			k.shows = map[string]seriesDetails{}
			done := time.Now()
			if wantFull {
				k.lastFull = done
				k.nextFull = done.Add(k.catalogInterval())
				k.lastFresh = done
			} else {
				k.lastFresh = done
			}
			k.nextVOD = done.Add(k.freshInterval())
			k.mu.Unlock()
		}
	}
	if err == nil && chErr != nil && !wantFull && !wantFresh {
		err = chErr
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.updating = false
	k.jobStage, k.jobDetail, k.jobDone, k.jobTotal = "", "", 0, 0
	if err != nil {
		k.lastErr = err.Error()
		if errors.Is(err, errKinoAccess) {
			k.data = kinoData{}
			k.shows = nil
			k.nextVOD = time.Time{}
			k.nextFull = time.Time{}
			k.lastFull = time.Time{}
			k.lastFresh = time.Time{}
			k.vodAt = time.Time{}
			k.links.clear()
		}
	}
}

func (k *kinoClient) notify() {
	_ = k.postForm("/v1/device/notify", url.Values{
		"title": {"epgbridge"}, "hardware": {"epgbridge"}, "software": {"epgbridge"},
	}, nil)
}

func (k *kinoClient) channels() (kinoData, error) {
	var raw json.RawMessage
	if err := k.get("/v1/tv", &raw); err != nil {
		return kinoData{}, err
	}
	channels, err := parseKinoTV(raw)
	if err != nil {
		return kinoData{}, err
	}
	d := kinoData{live: make(map[string]string)}
	groupID := kinoID("group", "tv")
	if len(channels) > 0 {
		d.groups = append(d.groups, category{ID: groupID, Name: kinoName + " · ТВ"})
	}
	for _, ch := range channels {
		key := ch.ID.String()
		stream := k.absolute(ch.Stream)
		if key == "" || stream == "" || d.live[kinoID("live", key)] != "" {
			continue
		}
		id := kinoID("live", key)
		d.live[id] = stream
		d.channels = append(d.channels, kinoChannel{
			ID: flexString(id), Name: firstNonEmpty(ch.Title, ch.Name, "Канал"),
			Logo: k.image(firstNonEmpty(ch.Logos.S, ch.Logos.M, ch.Logo)), Group: groupID,
		})
	}
	return d, nil
}

type kinoTVChannel struct {
	ID     flexString `json:"id"`
	Title  string     `json:"title"`
	Name   string     `json:"name"`
	Logo   string     `json:"logo"`
	Stream string     `json:"stream"`
	Logos  struct {
		S string `json:"s"`
		M string `json:"m"`
	} `json:"logos"`
}

func parseKinoTV(raw json.RawMessage) ([]kinoTVChannel, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil, errors.New("тв: пустой ответ")
	}
	var wrapped struct {
		Channels []kinoTVChannel `json:"channels"`
	}
	if raw[0] == '{' {
		if json.Unmarshal(raw, &wrapped) != nil {
			return nil, errors.New("тв: некорректный ответ")
		}
		return wrapped.Channels, nil
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("тв: некорректный ответ")
	}
	for _, item := range list {
		if json.Unmarshal(item, &wrapped) == nil && wrapped.Channels != nil {
			return wrapped.Channels, nil
		}
	}
	var channels []kinoTVChannel
	if json.Unmarshal(raw, &channels) != nil {
		return nil, errors.New("тв: некорректный ответ")
	}
	return channels, nil
}

type kinoState struct {
	NextPage int  `json:"next_page"`
	Done     bool `json:"done"`
}

type kinoCache struct {
	Movies      []movie              `json:"movies"`
	Series      []series             `json:"series"`
	Progress    map[string]kinoState `json:"progress"`
	Top         map[string][]string  `json:"top,omitempty"`
	TopAt       time.Time            `json:"top_at,omitempty"`
	VODAt       time.Time            `json:"vod_at,omitempty"`
	ExternalIDs bool                 `json:"external_ids,omitempty"`
	AnimeMeta   bool                 `json:"anime_meta,omitempty"`
}

func newKinoVOD() *kinoVOD {
	return &kinoVOD{
		byID: make(map[string]movie), native: make(map[string]string),
		shows: make(map[string]series), showIDs: make(map[string]string),
	}
}

const kinoTopLimit = 30

// kinoTopEvery is how often KinoPub's fresh/popular top lists are re-fetched.
const kinoTopEvery = 12 * time.Hour

func kinoParseRating(s string) float64 {
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v
}

func kinoPick[T any](ids []string, lookup func(string) (T, bool), fallback []T) []T {
	out := make([]T, 0, kinoTopLimit)
	for _, id := range ids {
		if item, ok := lookup(id); ok && len(out) < kinoTopLimit {
			out = append(out, item)
		}
	}
	if len(out) == 0 {
		if len(fallback) > kinoTopLimit {
			fallback = fallback[:kinoTopLimit]
		}
		out = append(out, fallback...)
	}
	return out
}

// rebuildCategories fills Новинки and Популярное from the top lists fetched
// from KinoPub (/v1/items/fresh and /v1/items/popular). Until those lists are
// known, it falls back to sorting the local catalog by year and rating.
func (v *kinoVOD) rebuildCategories() {
	v.movieCats = nil
	v.seriesCats = nil
	v.freshMovies = nil
	v.popMovies = nil
	v.freshSeries = nil
	v.popSeries = nil

	if len(v.movies) > 0 {
		mainID := kinoID("category", "movie")
		docuID := kinoID("category", "documovie")
		freshID := kinoID("category", "movie:fresh")
		popID := kinoID("category", "movie:popular")
		hasDocu := false
		for i := range v.movies {
			if v.movies[i].CategoryID == docuID {
				hasDocu = true
			} else {
				v.movies[i].CategoryID = mainID
			}
			v.byID[v.movies[i].ID] = v.movies[i]
		}
		byYear := append([]movie(nil), v.movies...)
		sort.SliceStable(byYear, func(i, j int) bool {
			return atoiDefault(byYear[i].Year) > atoiDefault(byYear[j].Year)
		})
		byRating := append([]movie(nil), v.movies...)
		sort.SliceStable(byRating, func(i, j int) bool {
			ri, rj := kinoParseRating(byRating[i].Rating), kinoParseRating(byRating[j].Rating)
			if ri != rj {
				return ri > rj
			}
			return atoiDefault(byRating[i].Year) > atoiDefault(byRating[j].Year)
		})
		lookup := func(id string) (movie, bool) { m, ok := v.byID[id]; return m, ok }
		v.freshMovies = kinoPick(v.topIDs["movie:fresh"], lookup, byYear)
		v.popMovies = kinoPick(v.topIDs["movie:popular"], lookup, byRating)
		for i := range v.freshMovies {
			v.freshMovies[i].CategoryID = freshID
		}
		for i := range v.popMovies {
			v.popMovies[i].CategoryID = popID
		}
		v.movieCats = []category{
			{ID: freshID, Name: "Новинки"},
			{ID: popID, Name: "Популярное"},
			{ID: mainID, Name: kinoName},
		}
		if hasDocu {
			v.movieCats = append(v.movieCats, category{ID: docuID, Name: kinoTypeNames["documovie"]})
		}
	}

	if len(v.series) > 0 {
		mainID := kinoID("category", "serial")
		docuID := kinoID("category", "docuserial")
		freshID := kinoID("category", "serial:fresh")
		popID := kinoID("category", "serial:popular")
		hasDocu := false
		for i := range v.series {
			if v.series[i].CategoryID == docuID {
				hasDocu = true
			} else {
				v.series[i].CategoryID = mainID
			}
			v.shows[v.series[i].ID] = v.series[i]
		}
		byYear := append([]series(nil), v.series...)
		sort.SliceStable(byYear, func(i, j int) bool {
			return atoiDefault(byYear[i].Year) > atoiDefault(byYear[j].Year)
		})
		byRating := append([]series(nil), v.series...)
		sort.SliceStable(byRating, func(i, j int) bool {
			ri, rj := kinoParseRating(byRating[i].Rating), kinoParseRating(byRating[j].Rating)
			if ri != rj {
				return ri > rj
			}
			return atoiDefault(byRating[i].Year) > atoiDefault(byRating[j].Year)
		})
		lookup := func(id string) (series, bool) { s, ok := v.shows[id]; return s, ok }
		v.freshSeries = kinoPick(v.topIDs["serial:fresh"], lookup, byYear)
		v.popSeries = kinoPick(v.topIDs["serial:popular"], lookup, byRating)
		for i := range v.freshSeries {
			v.freshSeries[i].CategoryID = freshID
		}
		for i := range v.popSeries {
			v.popSeries[i].CategoryID = popID
		}
		v.seriesCats = []category{
			{ID: freshID, Name: "Новинки"},
			{ID: popID, Name: "Популярное"},
			{ID: mainID, Name: kinoName},
		}
		if hasDocu {
			v.seriesCats = append(v.seriesCats, category{ID: docuID, Name: kinoTypeNames["docuserial"]})
		}
	}
}

func (v *kinoVOD) clone() *kinoVOD {
	c := newKinoVOD()
	c.topIDs = make(map[string][]string)
	if v == nil {
		return c
	}
	c.movies = append(c.movies, v.movies...)
	for k, m := range v.byID {
		c.byID[k] = m
	}
	for k, n := range v.native {
		c.native[k] = n
	}
	c.series = append(c.series, v.series...)
	for k, s := range v.shows {
		c.shows[k] = s
	}
	for k, n := range v.showIDs {
		c.showIDs[k] = n
	}
	c.topAt = v.topAt
	for k, ids := range v.topIDs {
		c.topIDs[k] = append([]string(nil), ids...)
	}
	c.rebuildCategories()
	return c
}

func (k *kinoClient) backfillDoneLocked() bool {
	if len(k.progress) == 0 {
		return false
	}
	for _, kind := range kinoMovieTypes {
		if !k.progress[kind].Done {
			return false
		}
	}
	for _, kind := range kinoShowTypes {
		if !k.progress[kind].Done {
			return false
		}
	}
	return true
}

func (k *kinoClient) loadCache() {
	if k.cachePath == "" {
		return
	}
	raw, err := os.ReadFile(k.cachePath)
	if err != nil {
		return
	}
	var cached kinoCache
	if json.Unmarshal(raw, &cached) != nil {
		return
	}
	v := newKinoVOD()
	for _, m := range cached.Movies {
		if m.ID == "" || m.FID == "" || v.native[m.ID] != "" {
			continue
		}
		v.movies = append(v.movies, m)
		v.byID[m.ID], v.native[m.ID] = m, m.FID
	}
	for _, s := range cached.Series {
		if s.ID == "" || s.FID == "" || v.showIDs[s.ID] != "" {
			continue
		}
		v.series = append(v.series, s)
		v.shows[s.ID], v.showIDs[s.ID] = s, s.FID
	}
	v.topIDs = cached.Top
	v.topAt = cached.TopAt
	if v.topIDs == nil {
		v.topIDs = map[string][]string{}
	}
	v.rebuildCategories()
	vodAt := cached.VODAt
	if vodAt.IsZero() {
		if info, err := os.Stat(k.cachePath); err == nil {
			vodAt = info.ModTime()
		}
	}
	k.mu.Lock()
	k.externalIDs = cached.ExternalIDs
	k.animeMeta = cached.AnimeMeta
	k.data.vod = v
	if cached.Progress != nil {
		k.progress = cached.Progress
	} else {
		k.progress = map[string]kinoState{}
	}
	if len(v.movies) > 0 || len(v.series) > 0 {
		k.vodAt = vodAt
		k.lastFull = vodAt
		k.lastFresh = vodAt
		if !vodAt.IsZero() {
			k.nextFull = vodAt.Add(k.catalogInterval())
			k.nextVOD = vodAt.Add(k.freshInterval())
		}
	}
	k.mu.Unlock()
	log.Printf("kinopub: загружен кэш с диска (%d фильмов, %d сериалов)", len(v.movies), len(v.series))
}

func (k *kinoClient) publishAndSave(v *kinoVOD, progress map[string]kinoState) {
	v.rebuildCategories()
	snap := v.clone()
	progCopy := make(map[string]kinoState, len(progress))
	for kind, st := range progress {
		progCopy[kind] = st
	}
	k.mu.Lock()
	if k.data.vod != nil && k.data.vod.topAt.After(v.topAt) && hasCompleteTop(k.data.vod.topIDs) {
		v.topIDs = make(map[string][]string, len(k.data.vod.topIDs))
		for key, ids := range k.data.vod.topIDs {
			v.topIDs[key] = append([]string(nil), ids...)
		}
		v.topAt = k.data.vod.topAt
		v.rebuildCategories()
		snap = v.clone()
	}
	k.data.vod = snap
	k.progress = progCopy
	vodAt := k.vodAt
	externalIDs := k.externalIDs
	animeMeta := k.animeMeta
	k.mu.Unlock()

	if k.cachePath == "" {
		return
	}
	payload, err := json.Marshal(kinoCache{
		Movies:      snap.movies,
		Series:      snap.series,
		Progress:    progCopy,
		Top:         snap.topIDs,
		TopAt:       snap.topAt,
		VODAt:       vodAt,
		ExternalIDs: externalIDs,
		AnimeMeta:   animeMeta,
	})
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(k.cachePath), 0o755)
	tmp := k.cachePath + ".tmp"
	if os.WriteFile(tmp, payload, 0o600) == nil {
		_ = os.Rename(tmp, k.cachePath)
	}
}

func (k *kinoClient) videos() (*kinoVOD, error) {
	k.mu.RLock()
	v := k.data.vod.clone()
	progress := make(map[string]kinoState, len(k.progress))
	for kind, st := range k.progress {
		progress[kind] = st
	}
	k.mu.RUnlock()

	for _, kind := range kinoMovieTypes {
		if err := k.syncType(v, progress, kind, true); err != nil {
			return nil, err
		}
	}
	for _, kind := range kinoShowTypes {
		if err := k.syncType(v, progress, kind, false); err != nil {
			return nil, err
		}
	}
	k.mu.Lock()
	k.vodAt = time.Now()
	k.mu.Unlock()
	k.publishAndSave(v, progress)
	return v.clone(), nil
}

func hasCompleteTop(top map[string][]string) bool {
	for _, key := range []string{"movie:fresh", "movie:popular", "serial:fresh", "serial:popular"} {
		if len(top[key]) == 0 {
			return false
		}
	}
	return true
}

// refreshTop asks KinoPub for its own top-30 lists (fresh and popular) for
// movies and series, adds any missing titles to the catalog, and stores the
// ordered IDs so the Новинки and Популярное categories match the site.
// The lists are re-fetched at most every kinoTopEvery unless force is set.
func (k *kinoClient) refreshTop(force bool) error {
	k.mu.RLock()
	v := k.data.vod.clone()
	progress := make(map[string]kinoState, len(k.progress))
	for kind, st := range k.progress {
		progress[kind] = st
	}
	k.mu.RUnlock()
	if !force && hasCompleteTop(v.topIDs) && time.Since(v.topAt) < kinoTopEvery {
		return nil
	}

	top := make(map[string][]string, 4)
	for _, kind := range []string{"movie", "serial"} {
		for _, list := range []string{"fresh", "popular"} {
			var page kinoPage
			path := fmt.Sprintf("/v1/items/%s?type=%s&perpage=%d", list, url.QueryEscape(kind), kinoTopLimit)
			if err := k.get(path, &page); err != nil {
				return err
			}
			ids := make([]string, 0, len(page.Items))
			for _, item := range page.Items {
				native := item.ID.String()
				if native == "" {
					continue
				}
				k.addItem(v, kind, item, kind == "movie")
				if kind == "movie" {
					ids = append(ids, kinoID("movie", native))
				} else {
					ids = append(ids, kinoID("series", native))
				}
			}
			top[kind+":"+list] = ids
		}
	}
	v.topIDs = top
	v.topAt = time.Now()
	k.publishAndSave(v, progress)
	return nil
}

func (k *kinoClient) syncFreshAll() (*kinoVOD, error) {
	k.mu.RLock()
	v := k.data.vod.clone()
	progress := make(map[string]kinoState, len(k.progress))
	for kind, st := range k.progress {
		progress[kind] = st
	}
	k.mu.RUnlock()

	for _, kind := range kinoMovieTypes {
		if err := k.syncFresh(v, progress, kind, true); err != nil {
			return nil, err
		}
	}
	for _, kind := range kinoShowTypes {
		if err := k.syncFresh(v, progress, kind, false); err != nil {
			return nil, err
		}
	}
	return v.clone(), nil
}

func (a *app) handleKinoRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	k := a.kinoSource()
	if k == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "КиноПаб не подключён или отключён"})
		return
	}
	go k.refreshCatalog(true)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

func (a *app) handleKinoBackup(w http.ResponseWriter, r *http.Request) {
	cachePath := filepath.Join(a.cfg.DataDir, "kinopub.json")
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="kinopub.json"`)
		data, err := os.ReadFile(cachePath)
		if err != nil {
			_, _ = w.Write([]byte(`{"movies":[],"series":[],"progress":{}}`))
			return
		}
		_, _ = w.Write(data)
	case http.MethodPost:
		defer r.Body.Close()
		data, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "не удалось прочитать файл"})
			return
		}
		var cached kinoCache
		if err := json.Unmarshal(data, &cached); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректный kinopub.json"})
			return
		}
		_ = os.MkdirAll(filepath.Dir(cachePath), 0o755)
		tmp := cachePath + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if err := os.Rename(tmp, cachePath); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		moviesCount := len(cached.Movies)
		seriesCount := len(cached.Series)
		topUpdated := false
		topErr := ""
		if k := a.kinoSource(); k != nil {
			k.loadCache()
			if err := k.refreshTop(true); err != nil {
				topErr = err.Error()
				log.Printf("kinopub: топ-подборки после загрузки базы не обновлены: %s", err)
			} else {
				topUpdated = true
			}
			if snap := k.snapshot().vod; snap != nil {
				moviesCount = len(snap.movies)
				seriesCount = len(snap.series)
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":         true,
			"movies":     moviesCount,
			"series":     seriesCount,
			"topUpdated": topUpdated,
			"topError":   topErr,
		})
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

func (k *kinoClient) syncType(v *kinoVOD, progress map[string]kinoState, kind string, movies bool) error {
	st := progress[kind]
	if st.Done {
		return k.syncFresh(v, progress, kind, movies)
	}
	return k.backfillType(v, progress, kind, movies)
}

// syncFresh fetches only newly updated items from page 1 using sort=-updated
// and stops as soon as a page contains no unseen IDs.
func (k *kinoClient) syncFresh(v *kinoVOD, progress map[string]kinoState, kind string, movies bool) error {
	const maxFreshPages = 10
	totalAdded := 0
	for page := 1; page <= maxFreshPages; page++ {
		var result kinoPage
		path := fmt.Sprintf("/v1/items?type=%s&sort=-updated&page=%d", url.QueryEscape(kind), page)
		if err := k.get(path, &result); err != nil {
			return fmt.Errorf("видеотека: %w", err)
		}
		if result.Items == nil {
			return errors.New("видеотека: в ответе нет списка")
		}
		added := 0
		for _, item := range result.Items {
			if k.addItem(v, kind, item, movies) {
				added++
			} else {
				v.patchExternalIDs(item, movies)
			}
		}
		totalAdded += added
		k.setKindProgress("Новинки", kind, page, kinoPageTotal(result, page))
		if added == 0 || doneKinoPage(result, page) {
			break
		}
		select {
		case <-k.ctx.Done():
			return k.ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	if totalAdded > 0 {
		log.Printf("kinopub: добавлено %d новинок (%s)", totalAdded, kind)
		k.publishAndSave(v, progress)
	}
	return nil
}

// backfillType walks pages from the last saved NextPage and persists progress
// every 20 pages so restarts or rate limits resume where they left off.
func (k *kinoClient) backfillType(v *kinoVOD, progress map[string]kinoState, kind string, movies bool) error {
	startPage := progress[kind].NextPage
	if startPage < 1 {
		startPage = 1
	}
	const saveEvery = 20
	for page := startPage; ; page++ {
		var result kinoPage
		path := fmt.Sprintf("/v1/items?type=%s&page=%d", url.QueryEscape(kind), page)
		if err := k.get(path, &result); err != nil {
			if page > startPage {
				k.publishAndSave(v, progress)
			}
			return fmt.Errorf("видеотека: %w", err)
		}
		if result.Items == nil {
			return errors.New("видеотека: в ответе нет списка")
		}
		for _, item := range result.Items {
			if !k.addItem(v, kind, item, movies) {
				v.patchExternalIDs(item, movies)
			}
		}
		k.setKindProgress("Каталог", kind, page, kinoPageTotal(result, page))
		if doneKinoPage(result, page) {
			progress[kind] = kinoState{NextPage: page + 1, Done: true}
			k.publishAndSave(v, progress)
			log.Printf("kinopub: первичная загрузка %s завершена (%d стр.)", kind, page)
			return nil
		}
		progress[kind] = kinoState{NextPage: page + 1, Done: false}
		if page%saveEvery == 0 {
			k.publishAndSave(v, progress)
			log.Printf("kinopub: %s стр. %d (фильмов: %d, сериалов: %d)", kind, page, len(v.movies), len(v.series))
		}
		if page >= kinoMaxPages || len(result.Items) == 0 {
			k.publishAndSave(v, progress)
			return errors.New("видеотека: не удалось загрузить все страницы")
		}
		select {
		case <-k.ctx.Done():
			k.publishAndSave(v, progress)
			return k.ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
}

func (k *kinoClient) loadType(v *kinoVOD, kind string, movies bool) error {
	return k.backfillType(v, map[string]kinoState{}, kind, movies)
}

// doneKinoPage stops at the last page. KinoPub reports pagination.total as the
// page count and pagination.total_items as the record count; page count is
// used directly when the record count is missing.
func doneKinoPage(result kinoPage, page int) bool {
	pages := atoiDefault(result.Pagination.Total.String())
	per := atoiDefault(result.Pagination.PerPage.String())
	totalItems := atoiDefault(result.Pagination.TotalItems.String())
	if totalItems > 0 && per > 0 {
		pages = (totalItems + per - 1) / per
	}
	current := atoiDefault(result.Pagination.Current.String())
	if current == 0 {
		current = page
	}
	if pages > 0 {
		return current >= pages
	}
	return len(result.Items) == 0
}

func (k *kinoClient) addItem(v *kinoVOD, kind string, item kinoItem, movies bool) bool {
	if item.Title == "" || item.ID == "" {
		return false
	}
	native := item.ID.String()
	poster := k.image(firstNonEmpty(item.Posters.Big, item.Posters.Medium, item.Posters.Small))
	rating := firstNonEmpty(item.KinopoiskRating.String(), item.IMDbRating.String(), item.Rating.String())
	genres := make([]string, 0, len(item.Genres))
	for _, g := range item.Genres {
		if g.Title != "" {
			genres = append(genres, g.Title)
		}
	}
	genreStr := strings.Join(genres, ", ")
	countryStr := kinoCountryList(item.Countries)
	catID := kinoID("category", kind)
	if movies {
		id := kinoID("movie", native)
		if v.native[id] != "" {
			return false
		}
		m := movie{
			ID: id, Name: item.Title, CategoryID: catID, Genre: genreStr,
			Country: countryStr, Subtype: item.Subtype,
			Plot: item.Plot, Icon: poster, Year: item.Year.String(), Rating: rating,
			KinopoiskID: tmdbExternalID(item.KinopoiskID.String()), IMDbID: normalizeIMDbID(item.IMDbID.String()),
			DurationSec: item.Duration.Total, FID: native,
		}
		if m.DurationSec == 0 {
			m.DurationSec = item.Duration.Average
		}
		v.movies = append(v.movies, m)
		v.byID[id], v.native[id] = m, native
		return true
	}
	id := kinoID("series", native)
	if v.showIDs[id] != "" {
		return false
	}
	s := series{
		ID: id, Name: item.Title, CategoryID: catID,
		Cover: poster, Plot: item.Plot, Year: item.Year.String(), Rating: rating,
		Cast: item.Cast, Director: item.Director, Genre: genreStr,
		Country: countryStr, Subtype: item.Subtype,
		KinopoiskID: tmdbExternalID(item.KinopoiskID.String()), IMDbID: normalizeIMDbID(item.IMDbID.String()),
		Trailer: item.Trailer.URL, FID: native, DurationSec: item.Duration.Average,
	}
	v.series = append(v.series, s)
	v.shows[id], v.showIDs[id] = s, native
	return true
}

func (k *kinoClient) seriesDetails(id string) (seriesDetails, error) {
	k.mu.RLock()
	if details, ok := k.shows[id]; ok {
		k.mu.RUnlock()
		return details, nil
	}
	vod := k.data.vod
	k.mu.RUnlock()
	if vod == nil {
		return seriesDetails{}, errors.New("сериал не найден")
	}
	info, ok := vod.shows[id]
	native := vod.showIDs[id]
	if !ok || native == "" {
		return seriesDetails{}, errors.New("сериал не найден")
	}
	var payload struct {
		Item kinoItem `json:"item"`
	}
	if err := k.get("/v1/items/"+url.PathEscape(native)+"?nolinks=1", &payload); err != nil {
		return seriesDetails{}, err
	}
	details := seriesDetails{Info: info}
	for _, season := range payload.Item.Seasons {
		seasonNum := atoiDefault(season.Number.String())
		if seasonNum < 1 {
			seasonNum = 1
		}
		for i, ep := range season.Episodes {
			num := atoiDefault(ep.Number.String())
			if num < 1 {
				num = i + 1
			}
			details.Episodes = append(details.Episodes, episode{
				ID: kinoEpisodeID(id, seasonNum, num), SeriesID: id,
				Season: seasonNum, EpisodeNum: num,
				Title:       firstNonEmpty(ep.Title, fmt.Sprintf("Серия %d", num)),
				DurationSec: atoiDefault(ep.Duration.String()),
				Icon:        k.image(ep.Thumbnail), FID: ep.ID.String(),
			})
		}
	}
	if len(details.Episodes) == 0 {
		return seriesDetails{}, errors.New("у сериала нет серий")
	}
	k.mu.Lock()
	if k.shows == nil {
		k.shows = map[string]seriesDetails{}
	}
	k.shows[id] = details
	k.mu.Unlock()
	return details, nil
}

func (k *kinoClient) movieStream(id string) (string, error) {
	vod := k.snapshot().vod
	if vod == nil {
		return "", errors.New("фильм не найден")
	}
	native := vod.native[id]
	if native == "" {
		return "", errors.New("фильм не найден")
	}
	var payload struct {
		Item kinoItem `json:"item"`
	}
	if err := k.get("/v1/items/"+url.PathEscape(native), &payload); err != nil {
		return "", err
	}
	if len(payload.Item.Videos) == 0 {
		return "", errors.New("нет ссылки на видео")
	}
	return k.bestFile(payload.Item.Videos[0].Files)
}

func (k *kinoClient) episodeStream(id string) (string, error) {
	seriesID, season, episode, ok := parseKinoEpisode(id)
	if !ok {
		return "", errors.New("серия не найдена")
	}
	vod := k.snapshot().vod
	if vod == nil {
		return "", errors.New("серия не найдена")
	}
	native := vod.showIDs[seriesID]
	if native == "" {
		return "", errors.New("серия не найдена")
	}
	var payload struct {
		Item kinoItem `json:"item"`
	}
	if err := k.get("/v1/items/"+url.PathEscape(native), &payload); err != nil {
		return "", err
	}
	for _, s := range payload.Item.Seasons {
		seasonNum := atoiDefault(s.Number.String())
		if seasonNum < 1 {
			seasonNum = 1
		}
		if seasonNum != season {
			continue
		}
		for i, ep := range s.Episodes {
			num := atoiDefault(ep.Number.String())
			if num < 1 {
				num = i + 1
			}
			if num == episode {
				return k.bestFile(ep.Files)
			}
		}
	}
	return "", errors.New("нет ссылки на серию")
}

func (k *kinoClient) bestFile(files []kinoFile) (string, error) {
	best, score := "", -1
	for _, file := range files {
		raw := firstNonEmpty(kinoURL(file.URL, "hls4", "hls2", "hls", "http"), kinoURL(file.URLs, "hls4", "hls2", "hls", "http"))
		link := k.absolute(raw)
		if link == "" {
			continue
		}
		n := file.H
		if n == 0 {
			n = file.W
		}
		if n >= score {
			best, score = link, n
		}
	}
	if best == "" {
		return "", errors.New("нет ссылки на видео")
	}
	return best, nil
}

func kinoURL(raw json.RawMessage, keys ...string) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		return ""
	}
	var obj map[string]string
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	for _, key := range keys {
		if obj[key] != "" {
			return obj[key]
		}
	}
	return ""
}

func (k *kinoClient) absolute(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		raw = k.origin + raw
	}
	if validStreamURL(raw) {
		return raw
	}
	return ""
}

func (k *kinoClient) image(raw string) string {
	s := k.absolute(raw)
	decoded, err := url.QueryUnescape(s)
	token := k.token()
	if err != nil || (token != "" && strings.Contains(decoded, token)) {
		return ""
	}
	return s
}

// get retries throttled (429), failing (5xx) and network-error responses with
// backoff, so a multi-minute catalog walk survives a short upstream hiccup.
func (k *kinoClient) get(path string, out any) error {
	delay := 2 * time.Second
	for attempt := 0; ; attempt++ {
		err := k.do(http.MethodGet, path, nil, out, true)
		if (!errors.Is(err, errKinoRetry) && !errors.Is(err, errKinoNetwork)) || attempt >= 10 {
			return err
		}
		log.Printf("kinopub: %s, повтор через %s", err, delay)
		select {
		case <-k.ctx.Done():
			return k.ctx.Err()
		case <-time.After(delay):
		}
		if delay < 30*time.Second {
			delay *= 2
		}
	}
}

func (k *kinoClient) postForm(path string, form url.Values, out any) error {
	return k.do(http.MethodPost, path, form, out, true)
}

func (k *kinoClient) do(method, path string, form url.Values, out any, retry bool) error {
	if err := k.ensureToken(); err != nil {
		return err
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(k.ctx, method, k.origin+path, body)
	if err != nil {
		return errors.New("некорректный адрес API")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+k.token())
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := k.api.Do(req)
	if err != nil {
		if k.ctx.Err() != nil {
			return k.ctx.Err()
		}
		return fmt.Errorf("%w: нет связи", errKinoNetwork)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 && retry && k.refreshTokens() == nil {
		return k.do(method, path, form, out, false)
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return errKinoAccess
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return fmt.Errorf("%w: HTTP %d", errKinoRetry, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API ответил HTTP %d", resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out) != nil {
		return errors.New("некорректный ответ API")
	}
	return nil
}

func (k *kinoClient) ensureToken() error {
	k.mu.RLock()
	access, expiry := k.access, k.expiry
	k.mu.RUnlock()
	if access == "" {
		return errKinoAccess
	}
	if !expiry.IsZero() && time.Now().After(expiry.Add(-2*time.Minute)) {
		return k.refreshTokens()
	}
	return nil
}

func (k *kinoClient) refreshTokens() error {
	k.mu.Lock()
	refresh, id, secret := k.refresh, k.clientID, k.clientSecret
	k.mu.Unlock()
	if refresh == "" || id == "" || secret == "" {
		return errKinoAccess
	}
	values := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {id},
		"client_secret": {secret}, "refresh_token": {refresh},
	}
	var payload struct {
		Access  string     `json:"access_token"`
		Refresh string     `json:"refresh_token"`
		Expires flexString `json:"expires_in"`
		Error   string     `json:"error"`
	}
	if err := k.oauth("/oauth2/token", values, &payload); err != nil {
		return err
	}
	if payload.Access == "" {
		return errKinoAccess
	}
	k.storeTokens(payload.Access, firstNonEmpty(payload.Refresh, refresh), payload.Expires.String())
	return nil
}

func (k *kinoClient) storeTokens(access, refresh, expires string) {
	sec := atoiDefault(expires)
	if sec <= 0 {
		sec = 3600
	}
	expiry := time.Now().Add(time.Duration(sec) * time.Second)
	k.mu.Lock()
	k.access, k.refresh, k.expiry = access, refresh, expiry
	persist := k.persist
	k.mu.Unlock()
	if persist != nil {
		persist(access, refresh, expiry)
	}
}

func (k *kinoClient) oauth(path string, values url.Values, out any) error {
	req, err := http.NewRequestWithContext(k.ctx, http.MethodPost, k.origin+path+"?"+values.Encode(), nil)
	if err != nil {
		return errors.New("некорректный адрес авторизации")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := k.api.Do(req)
	if err != nil {
		return errors.New("нет связи с сервером авторизации")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return errors.New("некорректный ответ авторизации")
	}
	var fail struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(data, &fail)
	if fail.Error == "authorization_pending" {
		return errKinoPending
	}
	if resp.StatusCode != http.StatusOK || fail.Error != "" {
		if fail.Error != "" {
			return fmt.Errorf("авторизация: %s", fail.Error)
		}
		return fmt.Errorf("авторизация ответила HTTP %d", resp.StatusCode)
	}
	if out != nil && json.Unmarshal(data, out) != nil {
		return errors.New("некорректный ответ авторизации")
	}
	return nil
}

func startKinoDevice(ctx context.Context, client *http.Client, origin, id, secret string) (kinoDeviceAuth, error) {
	k := &kinoClient{origin: origin, clientID: id, clientSecret: secret, api: client, ctx: ctx}
	values := url.Values{"grant_type": {"device_code"}, "client_id": {id}, "client_secret": {secret}}
	var payload struct {
		Code     string     `json:"code"`
		UserCode string     `json:"user_code"`
		URI      string     `json:"verification_uri"`
		Expires  flexString `json:"expires_in"`
		Interval flexString `json:"interval"`
	}
	if err := k.oauth("/oauth2/device", values, &payload); err != nil {
		return kinoDeviceAuth{}, err
	}
	if payload.Code == "" || payload.UserCode == "" {
		return kinoDeviceAuth{}, errors.New("сервер не вернул код устройства")
	}
	interval := time.Duration(atoiDefault(payload.Interval.String())) * time.Second
	if interval < 5*time.Second {
		interval = 5 * time.Second
	}
	expires := time.Duration(atoiDefault(payload.Expires.String())) * time.Second
	if expires <= 0 {
		expires = 10 * time.Minute
	}
	return kinoDeviceAuth{
		Code: payload.Code, UserCode: payload.UserCode,
		URI: strings.TrimSpace(payload.URI), Interval: interval,
		Expires: time.Now().Add(expires), Pending: true,
	}, nil
}

func (k *kinoClient) pollDevice() error {
	k.mu.RLock()
	device := k.device
	id, secret := k.clientID, k.clientSecret
	k.mu.RUnlock()
	if !device.Pending || device.Code == "" {
		return errors.New("код устройства не запрошен")
	}
	if time.Now().After(device.Expires) {
		k.mu.Lock()
		k.device.Pending = false
		k.device.LastError = "срок действия кода истёк"
		k.mu.Unlock()
		return errors.New("срок действия кода истёк")
	}
	values := url.Values{
		"grant_type": {"device_token"}, "client_id": {id},
		"client_secret": {secret}, "code": {device.Code},
	}
	var payload struct {
		Access  string     `json:"access_token"`
		Refresh string     `json:"refresh_token"`
		Expires flexString `json:"expires_in"`
	}
	err := k.oauth("/oauth2/device", values, &payload)
	if errors.Is(err, errKinoPending) {
		return errKinoPending
	}
	if err != nil {
		k.mu.Lock()
		k.device.LastError = err.Error()
		k.mu.Unlock()
		return err
	}
	if payload.Access == "" {
		return errors.New("сервер не вернул токен")
	}
	k.storeTokens(payload.Access, payload.Refresh, payload.Expires.String())
	k.mu.Lock()
	k.device = kinoDeviceAuth{}
	k.mu.Unlock()
	return nil
}

func (a *app) handleKinoAuth(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, a.kinoAuthView())
	case http.MethodPost:
		a.startKinoAuth(w, r)
	case http.MethodDelete:
		a.stopKinoAuth()
		writeJSON(w, http.StatusOK, a.kinoAuthView())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *app) kinoAuthView() map[string]any {
	cfg := a.currentConfig()
	view := map[string]any{
		"clientSet": cfg.KinoClientID != "" && cfg.KinoClientSecret != "",
		"connected": cfg.KinoAccess != "",
		"pending":   false,
		"uri":       "",
	}
	a.cfgMu.RLock()
	auth := a.kinoAuth
	a.cfgMu.RUnlock()
	if auth == nil {
		return view
	}
	auth.mu.Lock()
	defer auth.mu.Unlock()
	if auth.client == nil {
		return view
	}
	if auth.client.device.Pending && time.Since(auth.lastPoll) >= auth.client.device.Interval {
		auth.lastPoll = time.Now()
		err := auth.client.pollDevice()
		if err == nil {
			auth.client.mu.RLock()
			access, refresh, expiry := auth.client.access, auth.client.refresh, auth.client.expiry
			auth.client.mu.RUnlock()
			auth.client.stop()
			auth.client = nil
			a.cfgMu.Lock()
			a.cfg.KinoAccess, a.cfg.KinoRefresh, a.cfg.KinoExpiry = access, refresh, expiry
			cfg := a.cfg
			a.configureKinoLocked()
			a.cfgMu.Unlock()
			_ = a.saveLocalSettings(cfg)
			view["connected"] = true
			return view
		}
	}
	if auth.client != nil {
		for key, value := range auth.client.authView() {
			view[key] = value
		}
	}
	return view
}

func (a *app) startKinoAuth(w http.ResponseWriter, r *http.Request) {
	cfg := a.currentConfig()
	if cfg.KinoURL == "" || cfg.KinoClientID == "" || cfg.KinoClientSecret == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "сначала сохраните адрес API, client_id и client_secret своего API-клиента КиноПаб"})
		return
	}
	httpClient := a.client
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	device, err := startKinoDevice(r.Context(), httpClient, cfg.KinoURL, cfg.KinoClientID, cfg.KinoClientSecret)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	client := &kinoClient{
		origin: cfg.KinoURL, clientID: cfg.KinoClientID, clientSecret: cfg.KinoClientSecret,
		api: httpClient, ctx: ctx, stop: stop, device: device,
	}
	a.cfgMu.Lock()
	if a.kinoAuth != nil && a.kinoAuth.client != nil {
		a.kinoAuth.client.stop()
	}
	a.kinoAuth = &kinoAuthState{client: client}
	a.cfgMu.Unlock()
	writeJSON(w, http.StatusOK, a.kinoAuthView())
}

func (a *app) stopKinoAuth() {
	a.cfgMu.Lock()
	defer a.cfgMu.Unlock()
	if a.kinoAuth != nil && a.kinoAuth.client != nil {
		a.kinoAuth.client.stop()
	}
	a.kinoAuth = nil
}
