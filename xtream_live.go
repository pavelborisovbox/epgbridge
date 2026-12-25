package main

import (
	"compress/gzip"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// moscowLocation is the timezone advertised to Xtream clients in accountInfo.
// Lume sends archive start times as wall-clock time in this zone.
var moscowLocation = func() *time.Location {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return time.FixedZone("MSK", 3*60*60)
	}
	return loc
}()

func (a *app) xtreamLiveCategories() []map[string]any {
	return a.playlistCategories()
}

func (a *app) xtreamLiveStreams(r *http.Request, categoryID string) []map[string]any {
	return a.playlistStreams(r, categoryID)
}

func (a *app) playlistCategories() []map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.lib == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(a.lib.Groups))
	for _, group := range a.lib.sortedGroups() {
		if group.Hidden {
			continue
		}
		visible := false
		for _, ch := range a.lib.channelsInGroup(group.ID) {
			if ch.Available && !ch.Hidden {
				visible = true
				break
			}
		}
		if !visible {
			continue
		}
		out = append(out, map[string]any{
			"category_id":   strconv.Itoa(liveID(group.ID)),
			"category_name": a.lib.displayGroupName(group),
			"parent_id":     0,
		})
	}
	return out
}

func (a *app) playlistStreams(r *http.Request, categoryID string) []map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.lib == nil {
		return []map[string]any{}
	}
	base := a.publicBase(r)
	items := a.lib.VisibleOutput(a.epgIndex, base)
	out := make([]map[string]any, 0, len(items))
	num := 1
	for _, item := range items {
		ch := a.lib.channelByKey(item.Key)
		if ch == nil {
			continue
		}
		catID := strconv.Itoa(liveID(ch.GroupID))
		if categoryID != "" && categoryID != catID {
			continue
		}
		streamID := liveID(ch.Key)
		days := archiveDays(ch.TvgRec)
		entry := map[string]any{
			"num":                 num,
			"name":                item.Entry.Name,
			"stream_type":         "live",
			"stream_id":           streamID,
			"stream_icon":         item.Entry.Logo,
			"epg_channel_id":      ch.TvgID,
			"added":               "0",
			"is_adult":            0,
			"category_id":         catID,
			"custom_sid":          "",
			"tv_archive":          0,
			"direct_source":       "",
			"tv_archive_duration": 0,
		}
		if days > 0 {
			entry["tv_archive"] = 1
			entry["tv_archive_duration"] = days
		}
		if ch.Number != nil {
			entry["num"] = *ch.Number
		}
		out = append(out, entry)
		num++
	}
	return out
}

// liveChannel returns the provider URL and archive depth in days of the visible
// playlist channel with the given Xtream stream id.
func (a *app) liveChannel(id int) (string, int, bool) {
	if id == 0 {
		return "", 0, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.lib == nil {
		return "", 0, false
	}
	for _, ch := range a.lib.Channels {
		if !ch.Available || ch.Hidden || liveID(ch.Key) != id {
			continue
		}
		if group := a.lib.groupByID(ch.GroupID); group != nil && group.Hidden {
			continue
		}
		return ch.URL, archiveDays(ch.TvgRec), true
	}
	return "", 0, false
}

func (a *app) liveStreamURL(id string) string {
	want, _ := strconv.Atoi(id)
	stream, _, _ := a.liveChannel(want)
	return stream
}

// handleTimeshift serves Xtream catch-up requests in the path form Lume uses:
// /timeshift/{user}/{pass}/{minutes}/{Y-m-d:H-M}/{streamId}.{ext}
// The start time is wall-clock time in Moscow. The request is redirected to
// the provider's own archive, using the same ?utc=&lutc= form as the M3U output.
func (a *app) handleTimeshift(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 6 || parts[0] != "timeshift" {
		http.NotFound(w, r)
		return
	}
	user, _ := url.PathUnescape(parts[1])
	pass, _ := url.PathUnescape(parts[2])
	if !a.xtreamAuth(user, pass) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if minutes, err := strconv.Atoi(parts[3]); err != nil || minutes <= 0 {
		http.NotFound(w, r)
		return
	}
	start, err := time.ParseInLocation("2006-01-02:15-04", parts[4], moscowLocation)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	file := parts[5]
	if dot := strings.LastIndex(file, "."); dot > 0 {
		file = file[:dot]
	}
	id, _ := strconv.Atoi(file)
	streamURL, days, ok := a.liveChannel(id)
	if !ok || days <= 0 {
		http.NotFound(w, r)
		return
	}
	now := time.Now()
	if start.After(now) || now.Sub(start) > time.Duration(days)*24*time.Hour {
		http.Error(w, "archive is not available for this time", http.StatusNotFound)
		return
	}
	archive, err := archiveURL(streamURL, start.Unix(), now.Unix())
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, archive, http.StatusFound)
}

// archiveURL appends the provider's archive window to a live stream URL, keeping
// any existing query (usually a token) verbatim.
func archiveURL(streamURL string, start, now int64) (string, error) {
	u, err := url.Parse(streamURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid stream url")
	}
	window := fmt.Sprintf("utc=%d&lutc=%d", start, now)
	if strings.Contains(streamURL, "?") {
		return streamURL + "&" + window, nil
	}
	return streamURL + "?" + window, nil
}

func (a *app) handleXMLTV(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	user := firstNonEmpty(r.Form.Get("username"), r.URL.Query().Get("username"))
	pass := firstNonEmpty(r.Form.Get("password"), r.URL.Query().Get("password"))
	if !a.xtreamAuth(user, pass) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if !fileExists(a.epgOut()) {
		http.Error(w, "epg is not ready", http.StatusServiceUnavailable)
		return
	}
	file, err := os.Open(a.epgOut())
	if err != nil {
		http.Error(w, "epg is not ready", http.StatusServiceUnavailable)
		return
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		http.Error(w, "epg is not ready", http.StatusServiceUnavailable)
		return
	}
	defer gz.Close()
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = io.Copy(w, gz)
}

func liveID(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.TrimSpace(key)))
	id := int(h.Sum32() & 0x7fffffff)
	if id == 0 {
		return 1
	}
	return id
}
