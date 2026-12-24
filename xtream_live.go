package main

import (
	"compress/gzip"
	"hash/fnv"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
)

func (a *app) xtreamLiveCategories() []map[string]any {
	out := a.playlistCategories()
	for _, group := range a.uspehSource().snapshot().groups {
		out = append(out, map[string]any{
			"category_id": group.ID, "category_name": group.Name, "parent_id": 0,
		})
	}
	for _, group := range a.kinoSource().snapshot().groups {
		out = append(out, map[string]any{
			"category_id": group.ID, "category_name": group.Name, "parent_id": 0,
		})
	}
	return out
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

func (a *app) xtreamLiveStreams(r *http.Request, categoryID string) []map[string]any {
	out := a.playlistStreams(r, categoryID)
	for _, ch := range a.uspehSource().snapshot().channels {
		if categoryID != "" && categoryID != ch.Group {
			continue
		}
		out = append(out, map[string]any{
			"num": len(out) + 1, "name": ch.Name, "stream_type": "live",
			"stream_id": atoiDefault(ch.ID.String()), "stream_icon": ch.Logo,
			"epg_channel_id": ch.EPG.String(), "category_id": ch.Group, "direct_source": "",
			"added": "", "custom_sid": "", "tv_archive": 0, "tv_archive_duration": 0,
		})
	}
	for _, ch := range a.kinoSource().snapshot().channels {
		if categoryID != "" && categoryID != ch.Group {
			continue
		}
		out = append(out, map[string]any{
			"num": len(out) + 1, "name": ch.Name, "stream_type": "live",
			"stream_id": atoiDefault(ch.ID.String()), "stream_icon": ch.Logo,
			"epg_channel_id": "", "category_id": ch.Group, "direct_source": "",
			"added": "", "custom_sid": "", "tv_archive": 0, "tv_archive_duration": 0,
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
		entry := map[string]any{
			"num":                 num,
			"name":                item.Entry.Name,
			"stream_type":         "live",
			"stream_id":           streamID,
			"stream_icon":         item.Entry.Logo,
			"epg_channel_id":      ch.TvgID,
			"added":               "",
			"category_id":         catID,
			"custom_sid":          "",
			"tv_archive":          0,
			"direct_source":       ch.URL,
			"tv_archive_duration": 0,
		}
		if ch.Number != nil {
			entry["num"] = *ch.Number
		}
		out = append(out, entry)
		num++
	}
	return out
}

func (a *app) liveStreamURL(id string) string {
	want, _ := strconv.Atoi(id)
	if want == 0 {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.lib == nil {
		return ""
	}
	for _, ch := range a.lib.Channels {
		if !ch.Available || ch.Hidden || liveID(ch.Key) != want {
			continue
		}
		if group := a.lib.groupByID(ch.GroupID); group != nil && group.Hidden {
			continue
		}
		return ch.URL
	}
	return ""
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
