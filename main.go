package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type config struct {
	SeedM3UURL           string
	SeedEPGURL           string
	Listen               string
	IngressListen        string
	PublicURL            string
	DataDir              string
	AdminPassword        string
	PlaylistRefreshEvery time.Duration
	EPGRefreshEvery      time.Duration
	PortalLink           string
	PortalDisabled       bool
	UspehURL             string
	UspehToken           string
	UspehDisabled        bool
	KinoURL              string
	KinoClientID         string
	KinoClientSecret     string
	KinoAccess           string
	KinoRefresh          string
	KinoExpiry           time.Time
	KinoDisabled         bool
	KinoAutoFresh        bool
	KinoFreshEvery       time.Duration
	XtreamUsername       string
	XtreamPassword       string
	KidsEnabled          bool
	KidsUsername         string
	KidsPassword         string
	KidsMaxAge           int
	KidsForeignRatings   []string
	KidsTVGroups         []string
	HideAnime            bool
	HideAnimeKids        bool
	CatalogRefreshEvery  time.Duration
	TMDBAPIKey           string
	TMDBBaseURL          string
	TMDBImageBase        string
	IMDbAPIKey           string
	OMDbBaseURL          string
	KinopoiskAPIKey      string
	KinopoiskAPIKeys     []string
	KinopoiskBaseURL     string
}

type refreshStatus struct {
	PlaylistOK       time.Time `json:"playlistOk"`
	PlaylistError    string    `json:"playlistError,omitempty"`
	PlaylistNext     time.Time `json:"playlistNext"`
	PlaylistUpdating bool      `json:"playlistUpdating"`
	PlaylistStage    string    `json:"playlistStage,omitempty"`
	PlaylistDetail   string    `json:"playlistDetail,omitempty"`
	PlaylistPercent  int       `json:"playlistPercent"`
	EPGOK            time.Time `json:"epgOk"`
	EPGError         string    `json:"epgError,omitempty"`
	EPGNext          time.Time `json:"epgNext"`
	EPGUpdating      bool      `json:"epgUpdating"`
	EPGStage         string    `json:"epgStage,omitempty"`
	EPGDetail        string    `json:"epgDetail,omitempty"`
	EPGPercent       int       `json:"epgPercent"`
	Programmes       int       `json:"programmes"`
	Ready            bool      `json:"ready"`
	OutputDirty      bool      `json:"outputDirty"`
}

type persistStatus struct {
	PlaylistOK    time.Time `json:"playlistOk"`
	PlaylistError string    `json:"playlistError,omitempty"`
	EPGOK         time.Time `json:"epgOk"`
	EPGError      string    `json:"epgError,omitempty"`
	Programmes    int       `json:"programmes"`
	OutputDirty   bool      `json:"outputDirty"`
}

type app struct {
	cfg                 config
	cfgMu               sync.RWMutex
	cancelPortalRefresh context.CancelFunc
	uspeh               *uspehClient
	kino                *kinoClient
	kinoAuth            *kinoAuthState
	ageRatings          *ageRatingStore
	tmdbIDs             *tmdbIDStore
	client              *http.Client
	logos               *logoCache

	mu       sync.RWMutex
	lib      *Library
	sources  *SourceStore
	epgIndex nameIndex
	status   refreshStatus
	secret   []byte

	refreshMu     sync.Mutex
	epgMu         sync.Mutex
	epgWriteMu    sync.Mutex
	rebuildMu     sync.Mutex
	playlistReset chan struct{}
	epgReset      chan struct{}

	vodMu sync.RWMutex
	cat   *catalog
	vod   catalogStatus

	posterMu sync.Mutex
	posters  *posterCache

	agePace time.Duration
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "logos"), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "sources"), 0o755); err != nil {
		log.Fatal(err)
	}

	a := &app{
		cfg:     cfg,
		agePace: 250 * time.Millisecond,
		client: &http.Client{
			Timeout: 10 * time.Minute,
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				DialContext: (&net.Dialer{
					Timeout:   20 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 60 * time.Second,
			},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return fmt.Errorf("too many redirects")
				}
				return nil
			},
		},
		logos:      newLogoCache(filepath.Join(cfg.DataDir, "logos")),
		ageRatings: newAgeRatingStore(cfg.DataDir),
		tmdbIDs:    newTMDBIDStore(cfg.DataDir),
		lib:        newLibrary(),
		sources:    &SourceStore{},
	}
	if err := a.loadSecret(); err != nil {
		log.Fatal(err)
	}
	a.loadState()
	a.startVOD()
	a.startTMDBMatcher()

	if err := a.bootstrap(context.Background()); err != nil {
		log.Printf("startup: %s", a.safeErr(err))
	}

	a.playlistReset = make(chan struct{}, 1)
	a.epgReset = make(chan struct{}, 1)
	go a.playlistLoop()
	go a.epgLoop()

	mux := http.NewServeMux()
	a.routes(mux)

	if cfg.IngressListen != "" {
		go func() {
			log.Printf("ingress listening on %s", cfg.IngressListen)
			if err := http.ListenAndServe(cfg.IngressListen, ingressGuard(markIngress(mux))); err != nil {
				log.Fatal(err)
			}
		}()
	}

	log.Printf("listening on %s", cfg.Listen)
	if err := http.ListenAndServe(cfg.Listen, mux); err != nil {
		log.Fatal(err)
	}
}

func loadConfig() (config, error) {
	cfg := config{
		SeedM3UURL:           strings.TrimSpace(os.Getenv("M3U_URL")),
		SeedEPGURL:           strings.TrimSpace(os.Getenv("EPG_URL")),
		Listen:               envOr("LISTEN", ":8080"),
		IngressListen:        strings.TrimSpace(os.Getenv("INGRESS_LISTEN")),
		PublicURL:            strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_URL")), "/"),
		DataDir:              envOr("DATA_DIR", "./data"),
		AdminPassword:        os.Getenv("ADMIN_PASSWORD"),
		PlaylistRefreshEvery: 6 * time.Hour,
		EPGRefreshEvery:      12 * time.Hour,
		PortalLink:           strings.TrimSpace(os.Getenv("PORTAL_LINK")),
		XtreamUsername:       envOr("XTREAM_USERNAME", "portal"),
		XtreamPassword:       envOr("XTREAM_PASSWORD", "portal"),
		CatalogRefreshEvery:  12 * time.Hour,
		KinoFreshEvery:       12 * time.Hour,
		UspehURL:             strings.TrimSpace(os.Getenv("USPEH_URL")),
		UspehToken:           strings.TrimSpace(os.Getenv("USPEH_TOKEN")),
		KinoURL:              strings.TrimSpace(os.Getenv("KINOPUB_URL")),
		KinoClientID:         strings.TrimSpace(os.Getenv("KINOPUB_CLIENT_ID")),
		KinoClientSecret:     strings.TrimSpace(os.Getenv("KINOPUB_CLIENT_SECRET")),
		TMDBAPIKey:           strings.TrimSpace(os.Getenv("TMDB_API_KEY")),
		IMDbAPIKey:           strings.TrimSpace(os.Getenv("IMDB_API_KEY")),
		KinopoiskAPIKey:      strings.TrimSpace(os.Getenv("KINOPOISK_API_KEY")),
	}
	cfg.setKinopoiskKeys(parseKinopoiskKeys(cfg.KinopoiskAPIKey))
	if raw := strings.TrimSpace(os.Getenv("PLAYLIST_REFRESH_HOURS")); raw != "" {
		hours, err := time.ParseDuration(raw + "h")
		if err != nil {
			return cfg, fmt.Errorf("PLAYLIST_REFRESH_HOURS: %w", err)
		}
		cfg.PlaylistRefreshEvery = hours
	}
	if raw := strings.TrimSpace(os.Getenv("EPG_REFRESH_HOURS")); raw != "" {
		hours, err := time.ParseDuration(raw + "h")
		if err != nil {
			return cfg, fmt.Errorf("EPG_REFRESH_HOURS: %w", err)
		}
		cfg.EPGRefreshEvery = hours
	}
	if raw := strings.TrimSpace(os.Getenv("CATALOG_REFRESH_HOURS")); raw != "" {
		hours, err := time.ParseDuration(raw + "h")
		if err != nil {
			return cfg, fmt.Errorf("CATALOG_REFRESH_HOURS: %w", err)
		}
		cfg.CatalogRefreshEvery = hours
	}
	if raw := strings.TrimSpace(os.Getenv("KINO_FRESH_REFRESH_HOURS")); raw != "" {
		hours, err := time.ParseDuration(raw + "h")
		if err != nil {
			return cfg, fmt.Errorf("KINO_FRESH_REFRESH_HOURS: %w", err)
		}
		cfg.KinoFreshEvery = hours
	}
	applyHAOptions(&cfg)
	if origin, err := normalizePublicURL(cfg.PublicURL); err == nil {
		cfg.PublicURL = origin
	}
	if origin, err := normalizeUspehURL(cfg.UspehURL); err == nil {
		cfg.UspehURL = origin
	} else if cfg.UspehURL != "" {
		cfg.UspehURL = ""
	}
	if origin, err := normalizeKinoURL(cfg.KinoURL); err == nil {
		cfg.KinoURL = origin
	} else {
		cfg.KinoURL = ""
	}
	if cfg.XtreamUsername == "" {
		cfg.XtreamUsername = "portal"
	}
	if cfg.XtreamPassword == "" {
		cfg.XtreamPassword = "portal"
	}
	if cfg.CatalogRefreshEvery <= 0 {
		cfg.CatalogRefreshEvery = 12 * time.Hour
	}
	if cfg.KinoFreshEvery <= 0 {
		cfg.KinoFreshEvery = 12 * time.Hour
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func (a *app) libraryPath() string { return filepath.Join(a.cfg.DataDir, "library.json") }
func (a *app) sourcesPath() string { return filepath.Join(a.cfg.DataDir, "sources.json") }
func (a *app) sourcesDir() string  { return filepath.Join(a.cfg.DataDir, "sources") }
func (a *app) playlistCache(id string) string {
	return filepath.Join(a.sourcesDir(), "playlist-"+id+".m3u")
}
func (a *app) epgCache(id string) string {
	return filepath.Join(a.sourcesDir(), "epg-"+id+".xmltv")
}
func (a *app) playlistOut() string { return filepath.Join(a.cfg.DataDir, "playlist.m3u") }
func (a *app) epgOut() string      { return filepath.Join(a.cfg.DataDir, "epg.xml.gz") }
func (a *app) statusPath() string  { return filepath.Join(a.cfg.DataDir, "status.json") }

func (a *app) loadState() {
	if lib, err := loadLibrary(a.libraryPath()); err == nil {
		a.lib = lib
	}
	if store, err := loadSources(a.sourcesPath()); err == nil {
		a.sources = store
	}
	a.seedSourcesFromEnv()
	if data, err := os.ReadFile(a.statusPath()); err == nil {
		var st persistStatus
		if json.Unmarshal(data, &st) == nil {
			a.status.PlaylistOK = st.PlaylistOK
			a.status.PlaylistError = st.PlaylistError
			a.status.EPGOK = st.EPGOK
			a.status.EPGError = st.EPGError
			a.status.Programmes = st.Programmes
			a.status.OutputDirty = st.OutputDirty
		}
	}
	if idx, err := a.loadEPGIndex(); err == nil {
		a.epgIndex = idx
	}
	a.status.Ready = fileExists(a.playlistOut()) || len(a.lib.Channels) > 0
	a.status.PlaylistNext = nextRefreshAt(a.status.PlaylistOK, a.cfg.PlaylistRefreshEvery, time.Now())
	a.status.EPGNext = nextRefreshAt(a.status.EPGOK, a.cfg.EPGRefreshEvery, time.Now())
	a.syncLogoSourcesLocked()
}

func refreshDue(lastOK time.Time, every time.Duration, now time.Time) bool {
	if lastOK.IsZero() || every <= 0 {
		return true
	}
	return !now.Before(lastOK.Add(every))
}

func nextRefreshAt(lastOK time.Time, every time.Duration, now time.Time) time.Time {
	if lastOK.IsZero() || every <= 0 || refreshDue(lastOK, every, now) {
		return now
	}
	return lastOK.Add(every)
}

func (a *app) sourceCachesReady(kind string) bool {
	a.mu.RLock()
	sources := append([]Source(nil), a.sources.enabled(kind)...)
	a.mu.RUnlock()
	if len(sources) == 0 {
		return false
	}
	for _, src := range sources {
		path := a.playlistCache(src.ID)
		if kind == sourceKindEPG {
			path = a.epgCache(src.ID)
		}
		if !fileExists(path) {
			return false
		}
	}
	return true
}

func (a *app) playlistRefreshDue(now time.Time) bool {
	a.mu.RLock()
	channels := 0
	if a.lib != nil {
		channels = len(a.lib.Channels)
	}
	lastOK := a.status.PlaylistOK
	every := a.cfg.PlaylistRefreshEvery
	a.mu.RUnlock()
	if channels == 0 || !fileExists(a.playlistOut()) || !a.sourceCachesReady(sourceKindPlaylist) {
		return true
	}
	return refreshDue(lastOK, every, now)
}

func (a *app) epgRefreshDue(now time.Time) bool {
	a.mu.RLock()
	indexed := len(a.epgIndex.byID)
	lastOK := a.status.EPGOK
	every := a.cfg.EPGRefreshEvery
	a.mu.RUnlock()
	if !fileExists(a.epgOut()) || indexed == 0 || !a.sourceCachesReady(sourceKindEPG) {
		return true
	}
	return refreshDue(lastOK, every, now)
}

func (a *app) outputDirty() bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status.OutputDirty
}

func (a *app) startupRefresh() {
	now := time.Now()
	if a.playlistRefreshDue(now) {
		if err := a.refreshPlaylist(context.Background(), false); err != nil {
			log.Printf("background playlist refresh: %s", a.safeErr(err))
		}
	} else {
		log.Printf("using cached playlist")
		if a.outputDirty() {
			if err := a.rebuildPlaylist(); err != nil {
				log.Printf("rebuild cached playlist: %s", a.safeErr(err))
			}
		}
		a.mu.Lock()
		a.status.PlaylistNext = nextRefreshAt(a.status.PlaylistOK, a.cfg.PlaylistRefreshEvery, time.Now())
		a.mu.Unlock()
	}
	if a.epgRefreshDue(now) {
		if err := a.refreshEPG(context.Background(), false); err != nil {
			log.Printf("background epg refresh: %s", a.safeErr(err))
		}
	} else {
		log.Printf("using cached epg")
		if a.outputDirty() {
			if err := a.rebuildEPGIfReady(); err != nil {
				log.Printf("rebuild cached epg: %s", a.safeErr(err))
			} else {
				a.mu.Lock()
				a.status.OutputDirty = false
				a.saveStatusLocked()
				a.mu.Unlock()
			}
		}
		a.mu.Lock()
		a.status.EPGNext = nextRefreshAt(a.status.EPGOK, a.cfg.EPGRefreshEvery, time.Now())
		a.status.Ready = true
		a.mu.Unlock()
	}
}

func (a *app) seedSourcesFromEnv() {
	changed := false
	if a.cfg.SeedM3UURL != "" && len(a.sources.Playlists) == 0 {
		if _, err := a.sources.add(sourceKindPlaylist, "Основной плейлист", a.cfg.SeedM3UURL); err == nil {
			changed = true
		}
	}
	if a.cfg.SeedEPGURL != "" && len(a.sources.EPGs) == 0 {
		if _, err := a.sources.add(sourceKindEPG, "Основной гид", a.cfg.SeedEPGURL); err == nil {
			changed = true
		}
	}
	if changed {
		_ = saveSources(a.sourcesPath(), a.sources)
	}
}

func (a *app) persistSourcesLocked() error {
	return saveSources(a.sourcesPath(), a.sources)
}

func (a *app) loadEPGIndex() (nameIndex, error) {
	var all []epgChannel
	for _, src := range a.sources.enabled(sourceKindEPG) {
		path := a.epgCache(src.ID)
		if !fileExists(path) {
			continue
		}
		channels, err := parseXMLTVChannels(path)
		if err != nil {
			return nameIndex{}, err
		}
		all = append(all, prefixEPGChannels(src.ID, channels)...)
	}
	if len(all) == 0 {
		return nameIndex{}, fmt.Errorf("epg source missing")
	}
	return buildNameIndex(all), nil
}

func (a *app) saveStatusLocked() {
	st := persistStatus{
		PlaylistOK:    a.status.PlaylistOK,
		PlaylistError: a.status.PlaylistError,
		EPGOK:         a.status.EPGOK,
		EPGError:      a.status.EPGError,
		Programmes:    a.status.Programmes,
		OutputDirty:   a.status.OutputDirty,
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := a.statusPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, a.statusPath())
}

func (a *app) bootstrap(ctx context.Context) error {
	haveLibrary := fileExists(a.libraryPath())
	haveOutput := fileExists(a.playlistOut())
	haveSources := len(a.sources.Playlists) > 0 || len(a.sources.EPGs) > 0

	if !haveSources {
		log.Printf("no sources yet: add playlists and EPG in the editor")
		return nil
	}

	if haveLibrary && haveOutput {
		a.mu.Lock()
		a.status.Ready = true
		a.mu.Unlock()
		go a.startupRefresh()
		return nil
	}

	if err := a.refreshEPG(ctx, false); err != nil {
		log.Printf("initial epg refresh: %s", a.safeErr(err))
	}
	if err := a.refreshPlaylist(ctx, false); err != nil {
		return err
	}
	return nil
}

func (a *app) playlistLoop() {
	for {
		every := a.currentConfig().PlaylistRefreshEvery
		if every <= 0 {
			every = 6 * time.Hour
		}
		timer := time.NewTimer(every)
		select {
		case <-timer.C:
			if err := a.refreshPlaylist(context.Background(), true); err != nil {
				log.Printf("playlist refresh failed: %s", a.safeErr(err))
			}
		case <-a.playlistReset:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}

func (a *app) epgLoop() {
	for {
		every := a.currentConfig().EPGRefreshEvery
		if every <= 0 {
			every = 12 * time.Hour
		}
		timer := time.NewTimer(every)
		select {
		case <-timer.C:
			if err := a.refreshEPG(context.Background(), true); err != nil {
				log.Printf("epg refresh failed: %s", a.safeErr(err))
			}
		case <-a.epgReset:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}

func (a *app) applyRefreshSchedule() {
	cfg := a.currentConfig()
	now := time.Now()
	a.mu.Lock()
	a.status.PlaylistNext = nextRefreshAt(a.status.PlaylistOK, cfg.PlaylistRefreshEvery, now)
	a.status.EPGNext = nextRefreshAt(a.status.EPGOK, cfg.EPGRefreshEvery, now)
	a.mu.Unlock()

	a.vodMu.Lock()
	if !a.vod.UpdatedAt.IsZero() {
		a.vod.NextAt = a.vod.UpdatedAt.Add(cfg.CatalogRefreshEvery)
	}
	a.vodMu.Unlock()

	a.cfgMu.RLock()
	if a.uspeh != nil {
		a.uspeh.mu.Lock()
		a.uspeh.catalogEvery = cfg.CatalogRefreshEvery
		if !a.uspeh.lastVOD.IsZero() {
			a.uspeh.nextVOD = a.uspeh.lastVOD.Add(cfg.CatalogRefreshEvery)
		}
		a.uspeh.mu.Unlock()
	}
	if a.kino != nil {
		a.kino.mu.Lock()
		a.kino.catalogEvery = cfg.CatalogRefreshEvery
		a.kino.freshEvery = cfg.KinoFreshEvery
		if !a.kino.lastFull.IsZero() {
			a.kino.nextFull = a.kino.lastFull.Add(cfg.CatalogRefreshEvery)
		}
		freshFrom := a.kino.lastFresh
		if freshFrom.IsZero() {
			freshFrom = a.kino.lastFull
		}
		if !freshFrom.IsZero() {
			a.kino.nextVOD = freshFrom.Add(cfg.KinoFreshEvery)
		}
		a.kino.mu.Unlock()
	}
	a.cfgMu.RUnlock()

	signalRefreshReset(a.playlistReset)
	signalRefreshReset(a.epgReset)
}

func signalRefreshReset(ch chan struct{}) {
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (a *app) refreshPlaylist(ctx context.Context, scheduled bool) error {
	a.refreshMu.Lock()
	defer a.refreshMu.Unlock()

	a.mu.Lock()
	a.status.PlaylistUpdating = true
	a.status.PlaylistStage = "Готовлю обновление плейлиста"
	a.status.PlaylistDetail = ""
	a.status.PlaylistPercent = -1
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.status.PlaylistUpdating = false
		a.status.PlaylistStage = ""
		a.status.PlaylistDetail = ""
		a.status.PlaylistPercent = 0
		if scheduled {
			a.status.PlaylistNext = time.Now().Add(a.cfg.PlaylistRefreshEvery)
		}
		a.mu.Unlock()
	}()

	a.mu.RLock()
	playlists := append([]Source(nil), a.sources.enabled(sourceKindPlaylist)...)
	a.mu.RUnlock()
	if len(playlists) == 0 {
		err := fmt.Errorf("нет включённых плейлистов")
		a.mu.Lock()
		a.status.PlaylistError = err.Error()
		a.saveStatusLocked()
		a.mu.Unlock()
		return err
	}

	var firstErr error
	okCount := 0
	for i, src := range playlists {
		tmp := a.playlistCache(src.ID) + ".download"
		a.setPlaylistProgress("Скачиваю плейлист", fmt.Sprintf("%s (%d из %d)", src.Name, i+1, len(playlists)), -1)
		if err := a.fetchToFile(ctx, src.URL, tmp, func(done, total int64) {
			detail := src.Name
			if total > 0 {
				detail = fmt.Sprintf("%s: %s из %s", src.Name, formatBytes(done), formatBytes(total))
			} else if done > 0 {
				detail = fmt.Sprintf("%s: скачано %s", src.Name, formatBytes(done))
			}
			a.setPlaylistProgress("Скачиваю плейлист", detail, percentOf(done, total))
		}); err != nil {
			a.markSourceResult(sourceKindPlaylist, src.ID, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("download playlist: %w", err)
			}
			continue
		}
		if err := os.Rename(tmp, a.playlistCache(src.ID)); err != nil {
			os.Remove(tmp)
			a.markSourceResult(sourceKindPlaylist, src.ID, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		a.markSourceResult(sourceKindPlaylist, src.ID, nil)
		okCount++
	}
	if okCount == 0 {
		a.mu.Lock()
		a.status.PlaylistError = a.safeErrLocked(firstErr)
		a.saveStatusLocked()
		a.mu.Unlock()
		return firstErr
	}

	a.setPlaylistProgress("Разбираю плейлист", "Читаю каналы и сохраняю библиотеку", -1)
	if err := a.applyPlaylistFiles(false); err != nil {
		a.mu.Lock()
		a.status.PlaylistError = a.safeErrLocked(fmt.Errorf("parse playlist: %w", err))
		a.saveStatusLocked()
		a.mu.Unlock()
		return err
	}
	a.setPlaylistProgress("Собираю выходной плейлист", "Пишу M3U с tvg-id для Lume", -1)
	if err := a.rebuildPlaylist(); err != nil {
		return err
	}
	if err := a.rebuildEPGIfReady(); err != nil {
		log.Printf("rebuild epg after playlist: %s", a.safeErr(err))
	}
	go a.prefetchLogos()

	a.mu.Lock()
	a.status.PlaylistOK = time.Now()
	a.status.PlaylistError = ""
	a.status.Ready = true
	a.status.OutputDirty = false
	a.saveStatusLocked()
	a.mu.Unlock()
	return nil
}

func (a *app) refreshEPG(ctx context.Context, scheduled bool) error {
	a.epgMu.Lock()
	defer a.epgMu.Unlock()

	a.mu.Lock()
	a.status.EPGUpdating = true
	a.status.EPGStage = "Готовлю обновление гида"
	a.status.EPGDetail = "Большой XMLTV может обрабатываться несколько минут"
	a.status.EPGPercent = -1
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.status.EPGUpdating = false
		a.status.EPGStage = ""
		a.status.EPGDetail = ""
		a.status.EPGPercent = 0
		if scheduled {
			a.status.EPGNext = time.Now().Add(a.cfg.EPGRefreshEvery)
		}
		a.mu.Unlock()
	}()

	a.mu.RLock()
	epgs := append([]Source(nil), a.sources.enabled(sourceKindEPG)...)
	a.mu.RUnlock()
	if len(epgs) == 0 {
		err := fmt.Errorf("нет включённых источников EPG")
		a.mu.Lock()
		a.status.EPGError = err.Error()
		a.saveStatusLocked()
		a.mu.Unlock()
		return err
	}

	var firstErr error
	okCount := 0
	for i, src := range epgs {
		tmp := a.epgCache(src.ID) + ".download"
		a.setEPGProgress("Скачиваю гид", fmt.Sprintf("%s (%d из %d)", src.Name, i+1, len(epgs)), -1)
		if err := a.fetchToFile(ctx, src.URL, tmp, func(done, total int64) {
			detail := src.Name
			if total > 0 {
				detail = fmt.Sprintf("%s: %s из %s", src.Name, formatBytes(done), formatBytes(total))
			} else if done > 0 {
				detail = fmt.Sprintf("%s: скачано %s", src.Name, formatBytes(done))
			}
			a.setEPGProgress("Скачиваю гид", detail, percentOf(done, total))
		}); err != nil {
			a.markSourceResult(sourceKindEPG, src.ID, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("download epg: %w", err)
			}
			continue
		}
		a.setEPGProgress("Проверяю гид", "Читаю список каналов XMLTV", -1)
		if _, err := parseXMLTVChannels(tmp); err != nil {
			os.Remove(tmp)
			a.markSourceResult(sourceKindEPG, src.ID, err)
			if firstErr == nil {
				firstErr = fmt.Errorf("parse epg: %w", err)
			}
			continue
		}
		if err := os.Rename(tmp, a.epgCache(src.ID)); err != nil {
			os.Remove(tmp)
			a.markSourceResult(sourceKindEPG, src.ID, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		a.markSourceResult(sourceKindEPG, src.ID, nil)
		okCount++
	}
	if okCount == 0 {
		a.mu.Lock()
		a.status.EPGError = a.safeErrLocked(firstErr)
		a.saveStatusLocked()
		a.mu.Unlock()
		return firstErr
	}

	a.setEPGProgress("Читаю каналы гида", "Собираю индекс имён для сопоставления", -1)
	idx, err := a.loadEPGIndex()
	if err != nil {
		a.mu.Lock()
		a.status.EPGError = a.safeErrLocked(err)
		a.saveStatusLocked()
		a.mu.Unlock()
		return err
	}

	a.setEPGProgress("Сопоставляю каналы", "Ищу tvg-id по названиям", -1)
	a.mu.Lock()
	a.epgIndex = idx
	if len(a.lib.Channels) > 0 {
		a.lib.MatchChannels(a.epgIndex, nil, matchModeMissing, false)
		_ = a.persistLibraryLocked()
	}
	a.syncLogoSourcesLocked()
	a.mu.Unlock()

	if err := a.rebuildEPG(); err != nil {
		a.mu.Lock()
		a.status.EPGError = a.safeErrLocked(err)
		a.saveStatusLocked()
		a.mu.Unlock()
		return err
	}
	a.setEPGProgress("Собираю выходной плейлист", "Проставляю tvg-id в M3U", -1)
	if err := a.rebuildPlaylist(); err != nil {
		return err
	}
	go a.prefetchLogos()

	a.mu.Lock()
	a.status.EPGOK = time.Now()
	a.status.EPGError = ""
	a.status.OutputDirty = false
	a.saveStatusLocked()
	a.mu.Unlock()
	return nil
}

func (a *app) applyPlaylistFiles(firstImport bool) error {
	a.mu.RLock()
	playlists := append([]Source(nil), a.sources.enabled(sourceKindPlaylist)...)
	a.mu.RUnlock()

	var batches []playlistBatch
	for _, src := range playlists {
		path := a.playlistCache(src.ID)
		if !fileExists(path) {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		pl, err := parseM3U(f)
		f.Close()
		if err != nil {
			return err
		}
		batches = append(batches, playlistBatch{PlaylistID: src.ID, Items: pl.Items})
	}
	if len(batches) == 0 {
		return fmt.Errorf("playlist has no channels")
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if firstImport && len(a.lib.Channels) == 0 {
		a.lib = newLibrary()
	}
	_ = a.lib.ApplyPlaylists(batches)
	if len(a.epgIndex.byID) > 0 {
		stats := a.lib.MatchChannels(a.epgIndex, nil, matchModeMissing, false)
		log.Printf("matched %d channels, %d still unmatched", stats.Matched, stats.Unmatched)
	}
	if err := saveLibrary(a.libraryPath(), a.lib); err != nil {
		return err
	}
	a.syncLogoSourcesLocked()
	log.Printf("playlist applied: %d channels", len(a.lib.Channels))
	return nil
}

func (a *app) markSourceResult(kind, id string, srcErr error) {
	safe := ""
	if srcErr != nil {
		safe = a.safeErr(srcErr)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	src := a.sources.find(kind, id)
	if src == nil {
		return
	}
	if srcErr != nil {
		src.LastError = safe
		_ = a.persistSourcesLocked()
		return
	}
	src.LastOK = time.Now()
	src.LastError = ""
	_ = a.persistSourcesLocked()
}

func (a *app) persistLibraryLocked() error {
	return saveLibrary(a.libraryPath(), a.lib)
}

func (a *app) publicBase(r *http.Request) string {
	if pub := a.currentConfig().PublicURL; pub != "" {
		return pub
	}
	if r == nil {
		return ""
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		scheme = proto
	}
	host := r.Host
	if forwarded := r.Header.Get("X-Forwarded-Host"); forwarded != "" {
		host = forwarded
	}
	return scheme + "://" + host
}

func (a *app) outputPublicURL() string {
	cfg := a.currentConfig()
	if cfg.PublicURL != "" {
		return cfg.PublicURL
	}
	host := cfg.Listen
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	return "http://" + host
}

func (a *app) rebuildPlaylist() error {
	a.mu.RLock()
	items := a.lib.VisibleOutput(a.epgIndex, a.outputPublicURL())
	a.mu.RUnlock()

	entries := make([]playlistEntry, len(items))
	for i, item := range items {
		entries[i] = item.Entry
	}
	tmp := a.playlistOut() + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	epgURL := a.outputPublicURL() + "/epg.xml.gz"
	if err := writeM3U(f, entries, epgURL); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, a.playlistOut()); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (a *app) rebuildEPGIfReady() error {
	a.mu.RLock()
	ready := false
	for _, src := range a.sources.enabled(sourceKindEPG) {
		if fileExists(a.epgCache(src.ID)) {
			ready = true
			break
		}
	}
	a.mu.RUnlock()
	if !ready {
		return nil
	}
	a.mu.Lock()
	already := a.status.EPGUpdating
	if !already {
		a.status.EPGUpdating = true
		a.status.EPGStage = "Собираю гид для Lume"
		a.status.EPGDetail = "Отбираю программы только для нужных каналов"
		a.status.EPGPercent = -1
	}
	a.mu.Unlock()
	err := a.rebuildEPG()
	if !already {
		a.mu.Lock()
		a.status.EPGUpdating = false
		a.status.EPGStage = ""
		a.status.EPGDetail = ""
		a.status.EPGPercent = 0
		a.mu.Unlock()
	}
	return err
}

func (a *app) rebuildEPG() error {
	a.epgWriteMu.Lock()
	defer a.epgWriteMu.Unlock()
	defer func() {
		a.mu.Lock()
		if !a.status.EPGUpdating {
			a.status.EPGStage = ""
			a.status.EPGDetail = ""
			a.status.EPGPercent = 0
		}
		a.mu.Unlock()
	}()

	a.mu.RLock()
	keep := a.lib.KeepEPG(a.epgIndex, a.outputPublicURL())
	var files []epgSourceFile
	for _, src := range a.sources.enabled(sourceKindEPG) {
		path := a.epgCache(src.ID)
		if fileExists(path) {
			files = append(files, epgSourceFile{Path: path, SourceID: src.ID})
		}
	}
	a.mu.RUnlock()
	if len(files) == 0 {
		return fmt.Errorf("epg source missing")
	}
	a.setEPGProgress("Собираю гид для Lume", "Отбираю программы только для нужных каналов", -1)
	n, err := writeFilteredXMLTVSourcesProgress(files, a.epgOut(), keep, func(programmes int, read, total int64) {
		detail := fmt.Sprintf("отобрано %s программ", formatCount(programmes))
		if total > 0 {
			detail = fmt.Sprintf("%s, прочитано %s из %s", detail, formatBytes(read), formatBytes(total))
		}
		a.setEPGProgress("Собираю гид для Lume", detail, percentOf(read, total))
	})
	if err != nil {
		return err
	}
	a.mu.Lock()
	a.status.Programmes = n
	a.saveStatusLocked()
	a.mu.Unlock()
	log.Printf("filtered epg: %d channels, %d programmes", len(keep), n)
	return nil
}

func (a *app) markOutputsDirty() {
	a.mu.Lock()
	a.status.OutputDirty = true
	a.saveStatusLocked()
	a.mu.Unlock()
}

func (a *app) rebuildOutputs(epg bool) {
	if err := a.rebuildPlaylist(); err != nil {
		log.Printf("rebuild playlist: %s", a.safeErr(err))
	}
	if epg {
		if err := a.rebuildEPGIfReady(); err != nil {
			log.Printf("rebuild epg: %s", a.safeErr(err))
		}
	}
	a.mu.Lock()
	a.status.OutputDirty = false
	a.saveStatusLocked()
	a.syncLogoSourcesLocked()
	a.mu.Unlock()
	go a.prefetchLogos()
}

func (a *app) rebuildDirtyOutputs() {
	if !a.rebuildMu.TryLock() {
		return
	}
	defer a.rebuildMu.Unlock()

	a.mu.Lock()
	a.status.OutputDirty = false
	a.status.EPGUpdating = true
	a.status.EPGStage = "Собираю выход для Lume"
	a.status.EPGDetail = "Пересобираю плейлист и гид после ручных правок"
	a.status.EPGPercent = -1
	a.saveStatusLocked()
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.status.EPGUpdating = false
		a.status.EPGStage = ""
		a.status.EPGDetail = ""
		a.status.EPGPercent = 0
		a.mu.Unlock()
	}()

	if err := a.rebuildPlaylist(); err != nil {
		log.Printf("rebuild playlist: %s", a.safeErr(err))
		a.markOutputsDirty()
		return
	}
	if err := a.rebuildEPGIfReady(); err != nil {
		log.Printf("rebuild epg: %s", a.safeErr(err))
		a.markOutputsDirty()
		return
	}
	a.mu.Lock()
	a.syncLogoSourcesLocked()
	a.mu.Unlock()
	go a.prefetchLogos()
}

func (a *app) syncLogoSourcesLocked() {
	next := map[string]string{}
	for _, item := range a.lib.VisibleOutput(a.epgIndex, a.outputPublicURL()) {
		next[item.Key] = item.LogoSource
	}
	a.logos.SetSources(next)
}

func (a *app) prefetchLogos() {
	a.mu.RLock()
	var urls []string
	for _, item := range a.lib.VisibleOutput(a.epgIndex, a.outputPublicURL()) {
		if item.LogoSource != "" {
			urls = append(urls, item.LogoSource)
		}
	}
	a.mu.RUnlock()
	a.logos.Prefetch(urls)
}

func (a *app) fetchToFile(ctx context.Context, rawURL, dst string, report progressFunc) error {
	u, err := url.Parse(rawURL)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}

	switch u.Scheme {
	case "file":
		in, err := os.Open(u.Path)
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
		total := int64(-1)
		if info, statErr := in.Stat(); statErr == nil {
			total = info.Size()
		}
		err = copyWithProgress(out, in, total, report)
		in.Close()
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
	default:
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
		req.Header.Set("User-Agent", "epgbridge/1.0")
		resp, err := a.client.Do(req)
		if err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			out.Close()
			os.Remove(tmp)
			return fmt.Errorf("http %d", resp.StatusCode)
		}
		if err := copyWithProgress(out, resp.Body, resp.ContentLength, report); err != nil {
			out.Close()
			os.Remove(tmp)
			return err
		}
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func (a *app) safeErr(err error) string {
	if err == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.safeErrLocked(err)
}

func (a *app) safeErrLocked(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	var urls []string
	if a.sources != nil {
		urls = a.sources.urls()
	}
	if a.cfg.SeedM3UURL != "" {
		urls = append(urls, a.cfg.SeedM3UURL)
	}
	for _, raw := range urls {
		if raw == "" {
			continue
		}
		msg = strings.ReplaceAll(msg, raw, "[source]")
		if u, parseErr := url.Parse(raw); parseErr == nil && u.Path != "" && u.Path != "/" {
			msg = strings.ReplaceAll(msg, u.Path, "/[source]")
		}
	}
	return msg
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func htmlEscape(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(s)
}
