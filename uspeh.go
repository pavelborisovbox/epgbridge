package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	uspehName = "Успех ТВ"
	// Keep IDs above liveID and portal FIDs, but within exact JSON integers.
	uspehBase = 1 << 35
)

var errUspehAccess = errors.New("доступ отклонён, проверьте токен и подписку")

type uspehClient struct {
	token        string
	origin       string
	api          *http.Client
	media        *http.Client
	ctx          context.Context
	stop         context.CancelFunc
	catalogEvery time.Duration

	mu        sync.RWMutex
	data      uspehData
	updating  bool
	jobStage  string
	jobDetail string
	jobDone   int
	jobTotal  int
	lastErr   string
	nextVOD   time.Time
	lastVOD   time.Time
	links     uspehLinks
}

// Published slices and maps are immutable. URLs never enter the persisted
// VPortal catalog, channel library, backups or Xtream metadata.
type uspehData struct {
	groups   []category
	channels []uspehChannel
	live     map[string]string
	vod      *uspehVOD
}

type uspehChannel struct {
	ID     flexString `json:"id"`
	Name   string     `json:"name"`
	Group  string     `json:"group"`
	Logo   string     `json:"logo"`
	Stream string     `json:"stream_url"`
	EPG    flexString `json:"tvg_id"`
}

type uspehVOD struct {
	movies  []movie
	byID    map[string]movie
	series  []series
	shows   map[string]uspehShow
	streams map[string]string
}

type uspehShow struct {
	info     series
	count    int
	template string
}

type uspehItem struct {
	ID          flexString `json:"id"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Year        flexString `json:"year"`
	Rating      flexString `json:"rating"`
	Minutes     flexString `json:"duration_min"`
	Poster      string     `json:"poster"`
	Genres      []string   `json:"genres"`
	Stream      string     `json:"stream_url"`
	Episodes    flexString `json:"episodes_count"`
	Template    string     `json:"episode_tmpl"`
}

func normalizeUspehURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		strings.ContainsAny(raw, "?#") || strings.Trim(u.EscapedPath(), "/") != "" || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("укажите HTTPS-адрес портала Успех ТВ без пути, параметров и данных доступа")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errors.New("некорректный порт Успех ТВ")
		}
	}
	return "https://" + strings.TrimSuffix(strings.ToLower(u.Host), ":443"), nil
}

func (a *app) configureUspehLocked() {
	token := a.cfg.UspehToken
	origin := a.cfg.UspehURL
	var cached uspehData
	if old := a.uspeh; old != nil {
		if token == old.token && origin == old.origin {
			if a.cfg.UspehDisabled {
				// Keep only this subscription's in-memory catalog while paused.
				old.stop()
				return
			}
			if old.ctx.Err() == nil {
				return
			}
			cached = old.snapshot()
		}
		old.stop()
		a.uspeh = nil
	}
	if a.cfg.UspehDisabled || origin == "" || token == "" || a.client == nil {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	media := newUspehMediaClient()
	u := &uspehClient{
		token: token, origin: origin, ctx: ctx, stop: stop,
		data:         cached,
		catalogEvery: a.cfg.CatalogRefreshEvery,
		api: &http.Client{
			Transport: media.Transport, Timeout: 30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		media: media,
	}
	a.uspeh = u
	go func() {
		defer u.media.CloseIdleConnections()
		tick := time.NewTicker(10 * time.Minute)
		defer tick.Stop()
		u.refresh(true)
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				u.refresh(false)
			}
		}
	}()
}

func (a *app) uspehSource() *uspehClient {
	a.cfgMu.RLock()
	defer a.cfgMu.RUnlock()
	if a.cfg.UspehDisabled {
		return nil
	}
	return a.uspeh
}

func (u *uspehClient) snapshot() uspehData {
	if u == nil {
		return uspehData{}
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	return u.data
}

func (u *uspehClient) status() (int, int, bool, map[string]any) {
	if u == nil {
		return 0, 0, false, nil
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	var movies, shows int
	if v := u.data.vod; v != nil {
		movies, shows = len(v.movies), len(v.series)
	}
	return movies, shows, u.updating, map[string]any{
		"channels": len(u.data.channels), "movies": movies, "series": shows,
		"updating": u.updating, "error": u.lastErr,
		"stage": u.jobStage, "detail": u.jobDetail, "percent": progressPercent(u.jobDone, u.jobTotal),
		"updatedAt": formatTime(u.lastVOD), "nextAt": formatTime(u.nextVOD),
	}
}

func (u *uspehClient) setProgress(stage, detail string, done, total int) {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.jobStage, u.jobDetail, u.jobDone, u.jobTotal = stage, detail, done, total
	u.mu.Unlock()
}

func (u *uspehClient) refresh(force bool) {
	u.mu.Lock()
	if u.updating || u.ctx.Err() != nil {
		u.mu.Unlock()
		return
	}
	u.updating = true
	u.lastErr = ""
	u.jobStage, u.jobDetail, u.jobDone, u.jobTotal = "Читаю каналы", "", 1, 10
	loadVOD := force || time.Now().After(u.nextVOD)
	u.mu.Unlock()

	next, err := u.channels()
	if err == nil {
		u.mu.Lock()
		next.vod = u.data.vod
		u.data = next
		u.mu.Unlock()
		if loadVOD {
			var v *uspehVOD
			v, err = u.videos()
			if err == nil {
				u.mu.Lock()
				u.data.vod = v
				u.lastVOD = time.Now()
				u.nextVOD = u.lastVOD.Add(u.catalogEvery)
				u.mu.Unlock()
			}
		}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.updating = false
	u.jobStage, u.jobDetail, u.jobDone, u.jobTotal = "", "", 0, 0
	if err != nil {
		u.lastErr = err.Error()
		if errors.Is(err, errUspehAccess) {
			u.data = uspehData{}
			u.nextVOD = time.Time{}
			u.lastVOD = time.Time{}
			u.links.clear()
		}
	}
}

func (u *uspehClient) get(path string, out any) error {
	req, err := http.NewRequestWithContext(u.ctx, http.MethodGet, u.origin+path, nil)
	if err != nil {
		return errors.New("некорректный адрес портала")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+u.token)
	resp, err := u.api.Do(req)
	if err != nil {
		return errors.New("нет связи с порталом")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return errUspehAccess
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("портал ответил HTTP %d", resp.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out) != nil {
		return errors.New("некорректный ответ портала")
	}
	return nil
}

func uspehID(kind, key string) string {
	sum := sha256.Sum256([]byte(kind + ":" + key))
	n := binary.BigEndian.Uint64(sum[:])
	if kind == "series" {
		return strconv.FormatUint(uspehBase|(n>>29), 10)
	}
	return strconv.FormatUint(1<<48|(n>>16), 10)
}

func isUspehPlayback(kind, id string) bool {
	if kind == "uspeh" {
		return true
	}
	n := atoiDefault(id)
	if kind == "series" {
		return n/100000 >= uspehBase && n/100000 < 2*uspehBase
	}
	return n >= 1<<48 && n < 1<<49
}

func (u *uspehClient) absolute(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		raw = u.origin + raw
	}
	if validStreamURL(raw) {
		return raw
	}
	return ""
}

func (u *uspehClient) image(raw string) string {
	s := u.absolute(raw)
	decoded, err := url.QueryUnescape(s)
	if err != nil || strings.Contains(decoded, u.token) {
		return ""
	}
	return s
}

func (u *uspehClient) channels() (uspehData, error) {
	var response struct {
		Channels []uspehChannel `json:"channels"`
	}
	var d uspehData
	if err := u.get("/api/channels?raw=1", &response); err != nil {
		return d, err
	}
	d.live = make(map[string]string)
	groups := make(map[string]bool)
	denied := false
	for _, ch := range response.Channels {
		key := ch.ID.String()
		if strings.HasPrefix(strings.ToLower(key), "error_") {
			denied = true
			continue
		}
		id := uspehID("live", key)
		stream := u.absolute(ch.Stream)
		if key == "" || stream == "" || d.live[id] != "" {
			continue
		}
		group := firstNonEmpty(strings.TrimSpace(ch.Group), "Каналы")
		groupID := uspehID("group", group)
		if !groups[groupID] {
			d.groups = append(d.groups, category{ID: groupID, Name: uspehName + " · " + group})
			groups[groupID] = true
		}
		d.live[id] = stream
		if ch.EPG == "" {
			ch.EPG = ch.ID
		}
		ch.ID, ch.Group, ch.Logo, ch.Stream = flexString(id), groupID, u.image(ch.Logo), ""
		d.channels = append(d.channels, ch)
	}
	if len(d.channels) == 0 {
		if denied {
			return d, errUspehAccess
		}
		return d, errors.New("портал не вернул доступных каналов")
	}
	return d, nil
}

func (u *uspehClient) videos() (*uspehVOD, error) {
	v := &uspehVOD{byID: make(map[string]movie), shows: make(map[string]uspehShow), streams: make(map[string]string)}
	for _, kind := range []string{"movie", "series"} {
		for page := 1; ; page++ {
			var result struct {
				Items []uspehItem `json:"items"`
				Pages flexString  `json:"total_pages"`
			}
			path := fmt.Sprintf("/api/vod?raw=1&type=%s&page=%d&limit=200", kind, page)
			if err := u.get(path, &result); err != nil {
				return nil, fmt.Errorf("видеотека: %w", err)
			}
			if result.Items == nil {
				return nil, errors.New("видеотека: в ответе нет списка")
			}
			for _, item := range result.Items {
				u.addVideo(v, kind, item)
			}
			pages := atoiDefault(result.Pages.String())
			if pages < page {
				pages = page
			}
			label := "фильмы"
			index := 0
			if kind == "series" {
				label = "сериалы"
				index = 1
			}
			detail := fmt.Sprintf("%s · стр. %d", label, page)
			if pages > 1 {
				detail = fmt.Sprintf("%s · стр. %d из %d", label, page, pages)
			}
			u.setProgress("Каталог", detail, index*1000+page*1000/pages, 2000)
			if page >= atoiDefault(result.Pages.String()) {
				break
			}
			if page >= 500 || len(result.Items) == 0 {
				return nil, errors.New("видеотека: не удалось загрузить все страницы")
			}
			select {
			case <-u.ctx.Done():
				return nil, u.ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
	}
	return v, nil
}

func (u *uspehClient) addVideo(v *uspehVOD, kind string, item uspehItem) {
	if item.Title == "" {
		return
	}
	key := firstNonEmpty(item.ID.String(), item.Title+"|"+item.Year.String())
	id := uspehID(kind, key)
	cat := uspehID("category", kind)
	poster, added := u.image(item.Poster), addedFromFID(item.ID.String())
	if kind == "movie" {
		stream := u.absolute(item.Stream)
		if stream == "" || v.streams[id] != "" {
			return
		}
		m := movie{ID: id, Name: item.Title, CategoryID: cat, Plot: item.Description,
			Icon: poster, Year: item.Year.String(), Rating: item.Rating.String(),
			DurationSec: parseDuration(item.Minutes.String()), Added: added}
		v.movies = append(v.movies, m)
		v.byID[id], v.streams[id] = m, stream
		return
	}
	count := atoiDefault(item.Episodes.String())
	tmpl := u.absolute(item.Template)
	if count < 1 || count > 10000 || !strings.Contains(tmpl, "{episode}") || v.shows[id].count != 0 {
		return
	}
	s := series{ID: id, Name: item.Title, CategoryID: cat, Plot: item.Description,
		Cover: poster, Year: item.Year.String(), Rating: item.Rating.String(),
		Genre: strings.Join(item.Genres, ", "), Added: added}
	v.series = append(v.series, s)
	v.shows[id] = uspehShow{info: s, count: count, template: tmpl}
}

// Compact numeric episode IDs also work after restarting, before Lume opens
// the show again. The show number and episode fit in 53 bits together.
func (show uspehShow) details() seriesDetails {
	d := seriesDetails{Info: show.info, Episodes: make([]episode, 0, show.count)}
	for n := 1; n <= show.count; n++ {
		d.Episodes = append(d.Episodes, episode{
			ID: fmt.Sprintf("%s%05d", show.info.ID, n), SeriesID: show.info.ID,
			Season: 1, EpisodeNum: n, Title: fmt.Sprintf("Серия %d", n),
		})
	}
	return d
}

func (d uspehData) stream(kind, id string) string {
	if kind == "live" {
		return d.live[id]
	}
	if d.vod == nil {
		return ""
	}
	if kind == "movie" {
		return d.vod.streams[id]
	}
	if kind == "series" && len(id) > 5 {
		show := d.vod.shows[id[:len(id)-5]]
		n := atoiDefault(id[len(id)-5:])
		if n > 0 && n <= show.count {
			return strings.ReplaceAll(show.template, "{episode}", strconv.Itoa(n))
		}
	}
	return ""
}
