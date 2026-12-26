package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	libraryVersion   = 1
	ungroupedID      = "ungrouped"
	ungroupedName    = "Без группы"
	epgModeAuto      = "auto"
	epgModeManual    = "manual"
	epgModeCleared   = "cleared"
	matchModeMissing = "unmatched"
	matchModeAuto    = "auto"
)

type Library struct {
	Version             int       `json:"version"`
	Groups              []Group   `json:"groups"`
	Channels            []Channel `json:"channels"`
	DeletedSourceGroups []string  `json:"deletedSourceGroups,omitempty"`
	NextCustomGroup     int       `json:"nextCustomGroup"`
}

type Group struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	SourceName string `json:"sourceName,omitempty"`
	Hidden     bool   `json:"hidden"`
	Custom     bool   `json:"custom"`
	Order      int    `json:"order"`
}

type Channel struct {
	Key         string `json:"key"`
	PlaylistID  string `json:"playlistId,omitempty"`
	SourceName  string `json:"sourceName"`
	SourceGroup string `json:"sourceGroup"`
	URL         string `json:"url"`
	Duration    string `json:"duration"`
	TvgRec      string `json:"tvgRec"`
	SourceLogo  string `json:"sourceLogo,omitempty"`
	Available   bool   `json:"available"`
	IsNew       bool   `json:"isNew"`

	Name          string `json:"name,omitempty"`
	NameOverride  bool   `json:"nameOverride"`
	GroupID       string `json:"groupId"`
	GroupOverride bool   `json:"groupOverride"`
	Hidden        bool   `json:"hidden"`
	TvgID         string `json:"tvgId,omitempty"`
	EPGMode       string `json:"epgMode,omitempty"`
	Logo          string `json:"logo,omitempty"`
	LogoOverride  bool   `json:"logoOverride"`
	Number        *int   `json:"number,omitempty"`
	NumberManual  bool   `json:"numberManual"`
	Order         int    `json:"order"`
}

type libraryStats struct {
	Channels     int `json:"channels"`
	Visible      int `json:"visible"`
	Hidden       int `json:"hidden"`
	Unavailable  int `json:"unavailable"`
	Matched      int `json:"matched"`
	Unmatched    int `json:"unmatched"`
	Manual       int `json:"manual"`
	New          int `json:"new"`
	Archive      int `json:"archive"`
	Groups       int `json:"groups"`
	HiddenGroups int `json:"hiddenGroups"`
}

type matchStats struct {
	Matched   int      `json:"matched"`
	Unmatched int      `json:"unmatched"`
	Skipped   int      `json:"skipped"`
	Names     []string `json:"unmatchedNames"`
}

type outputChannel struct {
	Entry      playlistEntry
	Key        string
	LogoSource string
}

func isAnimeText(parts ...string) bool {
	for _, part := range parts {
		low := strings.ToLower(strings.ReplaceAll(part, "ё", "е"))
		if strings.Contains(low, "аниме") || strings.Contains(low, "anime") {
			return true
		}
	}
	return false
}

func (lib *Library) channelShown(ch Channel) bool {
	if !ch.Available || ch.Hidden {
		return false
	}
	if g := lib.groupByID(ch.GroupID); g != nil && g.Hidden {
		return false
	}
	return true
}

func newLibrary() *Library {
	return &Library{
		Version: libraryVersion,
		Groups: []Group{{
			ID:    ungroupedID,
			Name:  ungroupedName,
			Order: 0,
		}},
		NextCustomGroup: 1,
	}
}

func loadLibrary(path string) (*Library, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var lib Library
	if err := json.Unmarshal(data, &lib); err != nil {
		return nil, err
	}
	if lib.Version == 0 {
		lib.Version = libraryVersion
	}
	lib.ensureUngrouped()
	lib.reindexOrders()
	return &lib, nil
}

func saveLibrary(path string, lib *Library) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(lib, "", "  ")
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil {
		if err := copyFile(path, path+".bak"); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, in, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func channelKey(rawURL string) string {
	return makeChannelKey("", rawURL)
}

func makeChannelKey(playlistID, rawURL string) string {
	base := rawChannelKey(rawURL)
	if playlistID == "" {
		return base
	}
	return playlistID + ":" + base
}

func rawChannelKey(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	u, err := url.Parse(rawURL)
	if err != nil || u.Path == "" {
		return rawURL
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if isDigits(parts[i]) {
			return parts[i]
		}
	}
	u.RawQuery = ""
	u.Fragment = ""
	if u.String() != "" {
		return u.String()
	}
	return rawURL
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

func (lib *Library) ensureUngrouped() {
	if lib.groupByID(ungroupedID) == nil {
		lib.Groups = append(lib.Groups, Group{ID: ungroupedID, Name: ungroupedName, Order: len(lib.Groups)})
	}
}

func (lib *Library) groupByID(id string) *Group {
	for i := range lib.Groups {
		if lib.Groups[i].ID == id {
			return &lib.Groups[i]
		}
	}
	return nil
}

func (lib *Library) groupBySource(name string) *Group {
	for i := range lib.Groups {
		if !lib.Groups[i].Custom && lib.Groups[i].SourceName == name && lib.Groups[i].ID != ungroupedID {
			return &lib.Groups[i]
		}
	}
	return nil
}

func (lib *Library) channelByKey(key string) *Channel {
	for i := range lib.Channels {
		if lib.Channels[i].Key == key {
			return &lib.Channels[i]
		}
	}
	return nil
}

func (lib *Library) sourceGroupDeleted(name string) bool {
	for _, item := range lib.DeletedSourceGroups {
		if item == name {
			return true
		}
	}
	return false
}

func (lib *Library) displayName(ch Channel) string {
	if ch.NameOverride && strings.TrimSpace(ch.Name) != "" {
		return ch.Name
	}
	return ch.SourceName
}

func (lib *Library) displayGroupName(g Group) string {
	if strings.TrimSpace(g.Name) != "" {
		return g.Name
	}
	if g.SourceName != "" {
		return g.SourceName
	}
	return ungroupedName
}

func (lib *Library) ensureSourceGroup(sourceName string) *Group {
	sourceName = strings.TrimSpace(sourceName)
	if sourceName == "" || lib.sourceGroupDeleted(sourceName) {
		return lib.groupByID(ungroupedID)
	}
	if g := lib.groupBySource(sourceName); g != nil {
		return g
	}
	id := "src:" + sourceName
	if lib.groupByID(id) != nil {
		id = fmt.Sprintf("src:%s:%d", sourceName, len(lib.Groups)+1)
	}
	lib.Groups = append(lib.Groups, Group{
		ID:         id,
		Name:       sourceName,
		SourceName: sourceName,
		Order:      len(lib.Groups),
	})
	return lib.groupByID(id)
}

func (lib *Library) nextChannelOrder(groupID string) int {
	max := -1
	for _, ch := range lib.Channels {
		if ch.GroupID == groupID && ch.Order > max {
			max = ch.Order
		}
	}
	return max + 1
}

type playlistBatch struct {
	PlaylistID string
	Items      []playlistEntry
}

func (lib *Library) ApplyPlaylist(items []playlistEntry) (newKeys []string) {
	return lib.ApplyPlaylists([]playlistBatch{{Items: items}})
}

func (lib *Library) ApplyPlaylists(batches []playlistBatch) (newKeys []string) {
	firstImport := len(lib.Channels) == 0
	lib.ensureUngrouped()

	seen := map[string]bool{}
	for i := range lib.Channels {
		lib.Channels[i].IsNew = false
	}

	for _, batch := range batches {
		for _, item := range batch.Items {
			key := makeChannelKey(batch.PlaylistID, item.URL)
			if key == "" {
				continue
			}
			seen[key] = true
			groupName := strings.TrimSpace(item.Group)
			if ch := lib.channelByKey(key); ch != nil {
				ch.PlaylistID = batch.PlaylistID
				ch.SourceName = item.Name
				ch.SourceGroup = groupName
				ch.URL = item.URL
				ch.Duration = item.Duration
				ch.TvgRec = item.TvgRec
				if item.Logo != "" {
					ch.SourceLogo = item.Logo
				}
				ch.Available = true
				if !ch.GroupOverride {
					g := lib.ensureSourceGroup(groupName)
					if ch.GroupID != g.ID {
						ch.GroupID = g.ID
						ch.Order = lib.nextChannelOrder(g.ID)
					}
				} else if lib.groupByID(ch.GroupID) == nil {
					ch.GroupID = ungroupedID
					ch.GroupOverride = true
				}
				continue
			}

			g := lib.ensureSourceGroup(groupName)
			ch := Channel{
				Key:         key,
				PlaylistID:  batch.PlaylistID,
				SourceName:  item.Name,
				SourceGroup: groupName,
				URL:         item.URL,
				Duration:    item.Duration,
				TvgRec:      item.TvgRec,
				SourceLogo:  item.Logo,
				Available:   true,
				IsNew:       !firstImport,
				GroupID:     g.ID,
				Order:       lib.nextChannelOrder(g.ID),
			}
			lib.Channels = append(lib.Channels, ch)
			if !firstImport {
				newKeys = append(newKeys, key)
			}
		}
	}

	for i := range lib.Channels {
		if !seen[lib.Channels[i].Key] {
			lib.Channels[i].Available = false
			lib.Channels[i].IsNew = false
		}
	}
	if firstImport {
		lib.moveUngroupedLast()
	}
	lib.reindexOrders()
	return newKeys
}

func (lib *Library) moveUngroupedLast() {
	kept := make([]Group, 0, len(lib.Groups))
	var ungrouped *Group
	for i := range lib.Groups {
		if lib.Groups[i].ID == ungroupedID {
			g := lib.Groups[i]
			ungrouped = &g
			continue
		}
		kept = append(kept, lib.Groups[i])
	}
	if ungrouped != nil {
		kept = append(kept, *ungrouped)
	}
	lib.Groups = kept
}

func (lib *Library) MatchChannels(idx nameIndex, keys []string, mode string, onlyNew bool) matchStats {
	want := map[string]bool{}
	for _, key := range keys {
		want[key] = true
	}
	filterKeys := len(want) > 0
	stats := matchStats{}
	for i := range lib.Channels {
		ch := &lib.Channels[i]
		if filterKeys && !want[ch.Key] {
			continue
		}
		if onlyNew && !ch.IsNew {
			continue
		}
		if !ch.Available {
			continue
		}
		if ch.EPGMode == epgModeManual || ch.EPGMode == epgModeCleared {
			stats.Skipped++
			continue
		}
		if mode != matchModeAuto && ch.TvgID != "" {
			stats.Skipped++
			continue
		}

		found, ok := lookupChannel(idx, lib.displayName(*ch))
		if !ok {
			found, ok = lookupChannel(idx, ch.SourceName)
		}
		if !ok {
			stats.Unmatched++
			stats.Names = append(stats.Names, lib.displayName(*ch))
			continue
		}
		ch.TvgID = found.ID
		ch.EPGMode = epgModeAuto
		stats.Matched++
	}
	return stats
}

func (lib *Library) BindEPG(key, tvgID string) error {
	ch := lib.channelByKey(key)
	if ch == nil {
		return fmt.Errorf("channel not found")
	}
	tvgID = strings.TrimSpace(tvgID)
	if tvgID == "" {
		ch.TvgID = ""
		ch.EPGMode = epgModeCleared
		return nil
	}
	ch.TvgID = tvgID
	ch.EPGMode = epgModeManual
	return nil
}

func (lib *Library) ResetEPG(key string) error {
	ch := lib.channelByKey(key)
	if ch == nil {
		return fmt.Errorf("channel not found")
	}
	ch.TvgID = ""
	ch.EPGMode = ""
	return nil
}

func (lib *Library) CreateGroup(name string) (Group, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Group{}, fmt.Errorf("empty group name")
	}
	id := fmt.Sprintf("custom:%d", lib.NextCustomGroup)
	lib.NextCustomGroup++
	g := Group{ID: id, Name: name, Custom: true, Order: len(lib.Groups)}
	lib.Groups = append(lib.Groups, g)
	lib.reindexOrders()
	return g, nil
}

func (lib *Library) RenameGroup(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("empty group name")
	}
	g := lib.groupByID(id)
	if g == nil {
		return fmt.Errorf("group not found")
	}
	g.Name = name
	return nil
}

func (lib *Library) HideGroup(id string, hidden bool) error {
	g := lib.groupByID(id)
	if g == nil {
		return fmt.Errorf("group not found")
	}
	g.Hidden = hidden
	return nil
}

func (lib *Library) DeleteGroup(id string) error {
	if id == ungroupedID {
		return fmt.Errorf("cannot delete ungrouped")
	}
	g := lib.groupByID(id)
	if g == nil {
		return fmt.Errorf("group not found")
	}
	if !g.Custom && g.SourceName != "" && !lib.sourceGroupDeleted(g.SourceName) {
		lib.DeletedSourceGroups = append(lib.DeletedSourceGroups, g.SourceName)
	}
	for i := range lib.Channels {
		if lib.Channels[i].GroupID == id {
			lib.Channels[i].GroupID = ungroupedID
			lib.Channels[i].GroupOverride = true
			lib.Channels[i].Order = lib.nextChannelOrder(ungroupedID)
		}
	}
	kept := lib.Groups[:0]
	for _, item := range lib.Groups {
		if item.ID != id {
			kept = append(kept, item)
		}
	}
	lib.Groups = kept
	lib.reindexOrders()
	return nil
}

func (lib *Library) ReorderGroups(ids []string) error {
	if len(ids) == 0 {
		return fmt.Errorf("empty order")
	}
	byID := map[string]Group{}
	for _, g := range lib.Groups {
		byID[g.ID] = g
	}
	next := make([]Group, 0, len(lib.Groups))
	seen := map[string]bool{}
	for _, id := range ids {
		g, ok := byID[id]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		next = append(next, g)
	}
	for _, g := range lib.Groups {
		if !seen[g.ID] {
			next = append(next, g)
		}
	}
	lib.Groups = next
	lib.reindexOrders()
	return nil
}

func (lib *Library) UpdateChannel(key string, patch channelPatch) error {
	ch := lib.channelByKey(key)
	if ch == nil {
		return fmt.Errorf("channel not found")
	}
	if patch.Name != nil {
		name := strings.TrimSpace(*patch.Name)
		if name == "" || name == ch.SourceName {
			ch.Name = ""
			ch.NameOverride = false
		} else {
			ch.Name = name
			ch.NameOverride = true
		}
	}
	if patch.ClearName {
		ch.Name = ""
		ch.NameOverride = false
	}
	if patch.GroupID != nil {
		if lib.groupByID(*patch.GroupID) == nil {
			return fmt.Errorf("group not found")
		}
		if ch.GroupID != *patch.GroupID {
			ch.GroupID = *patch.GroupID
			ch.Order = lib.nextChannelOrder(*patch.GroupID)
		}
		src := lib.ensureSourceGroup(ch.SourceGroup)
		ch.GroupOverride = ch.GroupID != src.ID
	}
	if patch.Hidden != nil {
		ch.Hidden = *patch.Hidden
	}
	if patch.Logo != nil {
		logo := strings.TrimSpace(*patch.Logo)
		if logo == "" {
			ch.Logo = ""
			ch.LogoOverride = false
		} else {
			ch.Logo = logo
			ch.LogoOverride = true
		}
	}
	if patch.ClearLogo {
		ch.Logo = ""
		ch.LogoOverride = false
	}
	if patch.Number != nil {
		n := *patch.Number
		ch.Number = &n
		ch.NumberManual = true
	}
	if patch.ClearNumber {
		ch.Number = nil
		ch.NumberManual = false
	}
	if patch.TvgID != nil {
		if err := lib.BindEPG(key, *patch.TvgID); err != nil {
			return err
		}
	}
	if patch.ResetEPG {
		if err := lib.ResetEPG(key); err != nil {
			return err
		}
	}
	lib.reindexOrders()
	return nil
}

type channelPatch struct {
	Name        *string `json:"name"`
	ClearName   bool    `json:"clearName"`
	GroupID     *string `json:"groupId"`
	Hidden      *bool   `json:"hidden"`
	Logo        *string `json:"logo"`
	ClearLogo   bool    `json:"clearLogo"`
	Number      *int    `json:"number"`
	ClearNumber bool    `json:"clearNumber"`
	TvgID       *string `json:"tvgId"`
	ResetEPG    bool    `json:"resetEpg"`
}

func (lib *Library) ReorderChannels(groupID string, keys []string) error {
	if lib.groupByID(groupID) == nil {
		return fmt.Errorf("group not found")
	}
	order := 0
	seen := map[string]bool{}
	for _, key := range keys {
		ch := lib.channelByKey(key)
		if ch == nil || ch.GroupID != groupID {
			continue
		}
		ch.Order = order
		order++
		seen[key] = true
	}
	rest := lib.channelsInGroup(groupID)
	for _, ch := range rest {
		if seen[ch.Key] {
			continue
		}
		if c := lib.channelByKey(ch.Key); c != nil {
			c.Order = order
			order++
		}
	}
	return nil
}

func (lib *Library) Bulk(keys []string, action, groupID string) error {
	if len(keys) == 0 {
		return fmt.Errorf("no channels selected")
	}
	switch action {
	case "move":
		if lib.groupByID(groupID) == nil {
			return fmt.Errorf("group not found")
		}
		for _, key := range keys {
			gid := groupID
			if err := lib.UpdateChannel(key, channelPatch{GroupID: &gid}); err != nil {
				return err
			}
		}
	case "hide", "show":
		hidden := action == "hide"
		for _, key := range keys {
			if err := lib.UpdateChannel(key, channelPatch{Hidden: &hidden}); err != nil {
				return err
			}
		}
	case "resetEPG":
		for _, key := range keys {
			if err := lib.ResetEPG(key); err != nil {
				return err
			}
		}
	case "resetName":
		for _, key := range keys {
			if err := lib.UpdateChannel(key, channelPatch{ClearName: true}); err != nil {
				return err
			}
		}
	case "resetLogo":
		for _, key := range keys {
			if err := lib.UpdateChannel(key, channelPatch{ClearLogo: true}); err != nil {
				return err
			}
		}
	case "resetNumber":
		for _, key := range keys {
			if err := lib.UpdateChannel(key, channelPatch{ClearNumber: true}); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unknown action")
	}
	lib.reindexOrders()
	return nil
}

func (lib *Library) AutoNumber(overwriteManual bool) {
	n := 1
	for _, g := range lib.sortedGroups() {
		if g.Hidden {
			continue
		}
		for _, ch := range lib.channelsInGroup(g.ID) {
			if !lib.channelShown(ch) {
				continue
			}
			c := lib.channelByKey(ch.Key)
			if c == nil {
				continue
			}
			if c.NumberManual && !overwriteManual {
				n++
				continue
			}
			num := n
			c.Number = &num
			if overwriteManual {
				c.NumberManual = false
			}
			n++
		}
	}
}

func (lib *Library) sortedGroups() []Group {
	out := append([]Group(nil), lib.Groups...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order == out[j].Order {
			return out[i].Name < out[j].Name
		}
		return out[i].Order < out[j].Order
	})
	return out
}

func (lib *Library) channelsInGroup(groupID string) []Channel {
	var out []Channel
	for _, ch := range lib.Channels {
		if ch.GroupID == groupID {
			out = append(out, ch)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Order == out[j].Order {
			return lib.displayName(out[i]) < lib.displayName(out[j])
		}
		return out[i].Order < out[j].Order
	})
	return out
}

func (lib *Library) reindexOrders() {
	for i := range lib.Groups {
		lib.Groups[i].Order = i
	}
	for _, g := range lib.Groups {
		order := 0
		channels := lib.channelsInGroup(g.ID)
		for _, ch := range channels {
			if c := lib.channelByKey(ch.Key); c != nil {
				c.Order = order
				order++
			}
		}
	}
}

func (lib *Library) logoSource(ch Channel, idx nameIndex) string {
	if ch.LogoOverride && strings.TrimSpace(ch.Logo) != "" {
		return ch.Logo
	}
	if ch.TvgID != "" {
		if epg, ok := idx.byID[ch.TvgID]; ok && epg.Icon != "" {
			return epg.Icon
		}
	}
	return ch.SourceLogo
}

func (lib *Library) VisibleOutput(idx nameIndex, publicURL string) []outputChannel {
	publicURL = strings.TrimRight(publicURL, "/")
	var out []outputChannel
	for _, g := range lib.sortedGroups() {
		if g.Hidden {
			continue
		}
		for _, ch := range lib.channelsInGroup(g.ID) {
			if !lib.channelShown(ch) {
				continue
			}
			name := lib.displayName(ch)
			entry := playlistEntry{
				Name:     name,
				URL:      ch.URL,
				Group:    lib.displayGroupName(g),
				Duration: ch.Duration,
				TvgRec:   ch.TvgRec,
				TvgID:    ch.TvgID,
				TvgName:  name,
			}
			if ch.Number != nil {
				entry.TvgChno = strconv.Itoa(*ch.Number)
			}
			logoSrc := lib.logoSource(ch, idx)
			if logoSrc != "" && publicURL != "" {
				entry.Logo = publicURL + "/logo/" + url.PathEscape(ch.Key)
			}
			out = append(out, outputChannel{Entry: entry, Key: ch.Key, LogoSource: logoSrc})
		}
	}
	return out
}

func (lib *Library) KeepEPG(idx nameIndex, publicURL string) []epgChannel {
	seen := map[string]bool{}
	var keep []epgChannel
	for _, item := range lib.VisibleOutput(idx, publicURL) {
		if item.Entry.TvgID == "" || seen[item.Entry.TvgID] {
			continue
		}
		seen[item.Entry.TvgID] = true
		ch, ok := idx.byID[item.Entry.TvgID]
		if !ok {
			ch = epgChannel{ID: item.Entry.TvgID, Names: []string{item.Entry.Name}}
		}
		if item.LogoSource != "" && publicURL != "" {
			ch.Icon = strings.TrimRight(publicURL, "/") + "/logo/" + url.PathEscape(item.Key)
		} else {
			ch.Icon = ""
		}
		keep = append(keep, ch)
	}
	return keep
}

func (lib *Library) Stats() libraryStats {
	st := libraryStats{Channels: len(lib.Channels), Groups: len(lib.Groups)}
	hiddenGroups := map[string]bool{}
	for _, g := range lib.Groups {
		if g.Hidden {
			st.HiddenGroups++
			hiddenGroups[g.ID] = true
		}
	}
	for _, ch := range lib.Channels {
		if !ch.Available {
			st.Unavailable++
		}
		visible := lib.channelShown(ch)
		if visible {
			st.Visible++
			if ch.TvgID == "" {
				st.Unmatched++
			} else {
				st.Matched++
			}
		} else if ch.Available {
			st.Hidden++
		}
		if ch.EPGMode == epgModeManual {
			st.Manual++
		}
		if ch.IsNew {
			st.New++
		}
		if ch.TvgRec != "" && ch.TvgRec != "0" {
			st.Archive++
		}
	}
	return st
}

func (lib *Library) editorPayload() map[string]any {
	groups := make([]map[string]any, 0, len(lib.Groups))
	for _, g := range lib.sortedGroups() {
		count, visible := 0, 0
		for _, ch := range lib.Channels {
			if ch.GroupID != g.ID {
				continue
			}
			count++
			if lib.channelShown(ch) {
				visible++
			}
		}
		groups = append(groups, map[string]any{
			"id":         g.ID,
			"name":       lib.displayGroupName(g),
			"sourceName": g.SourceName,
			"hidden":     g.Hidden,
			"custom":     g.Custom,
			"order":      g.Order,
			"count":      count,
			"visible":    visible,
		})
	}
	channels := make([]map[string]any, 0, len(lib.Channels))
	for _, g := range lib.sortedGroups() {
		for _, ch := range lib.channelsInGroup(g.ID) {
			channels = append(channels, lib.editorChannel(ch))
		}
	}
	for _, ch := range lib.Channels {
		if lib.groupByID(ch.GroupID) == nil {
			channels = append(channels, lib.editorChannel(ch))
		}
	}
	return map[string]any{
		"groups":   groups,
		"channels": channels,
		"stats":    lib.Stats(),
	}
}

func (lib *Library) editorChannel(ch Channel) map[string]any {
	item := map[string]any{
		"key":          ch.Key,
		"name":         lib.displayName(ch),
		"playlistId":   ch.PlaylistID,
		"sourceName":   ch.SourceName,
		"nameOverride": ch.NameOverride,
		"groupId":      ch.GroupID,
		"sourceGroup":  ch.SourceGroup,
		"hidden":       ch.Hidden,
		"available":    ch.Available,
		"isNew":        ch.IsNew,
		"tvgRec":       ch.TvgRec,
		"archive":      ch.TvgRec != "" && ch.TvgRec != "0",
		"tvgId":        ch.TvgID,
		"epgMode":      ch.EPGMode,
		"logoOverride": ch.LogoOverride,
		"logo":         ch.Logo,
		"order":        ch.Order,
		"numberManual": ch.NumberManual,
	}
	if ch.Number != nil {
		item["number"] = *ch.Number
	}
	return item
}
