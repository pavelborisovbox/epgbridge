package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	sourceKindPlaylist = "playlist"
	sourceKindEPG      = "epg"
)

type SourceStore struct {
	Playlists []Source `json:"playlists"`
	EPGs      []Source `json:"epgs"`
}

type Source struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	URL       string    `json:"url"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	LastOK    time.Time `json:"lastOk,omitempty"`
	LastError string    `json:"lastError,omitempty"`
}

func newSourceID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func loadSources(path string) (*SourceStore, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &SourceStore{}, nil
		}
		return nil, err
	}
	var store SourceStore
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, err
	}
	return &store, nil
}

func saveSources(path string, store *SourceStore) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func (s *SourceStore) list(kind string) []Source {
	if kind == sourceKindEPG {
		return s.EPGs
	}
	return s.Playlists
}

func (s *SourceStore) setList(kind string, items []Source) {
	if kind == sourceKindEPG {
		s.EPGs = items
		return
	}
	s.Playlists = items
}

func (s *SourceStore) find(kind, id string) *Source {
	items := s.list(kind)
	for i := range items {
		if items[i].ID == id {
			if kind == sourceKindEPG {
				return &s.EPGs[i]
			}
			return &s.Playlists[i]
		}
	}
	return nil
}

func (s *SourceStore) findAny(id string) (string, *Source) {
	if src := s.find(sourceKindPlaylist, id); src != nil {
		return sourceKindPlaylist, src
	}
	if src := s.find(sourceKindEPG, id); src != nil {
		return sourceKindEPG, src
	}
	return "", nil
}

func (s *SourceStore) add(kind, name, rawURL string) (Source, error) {
	name = strings.TrimSpace(name)
	rawURL = strings.TrimSpace(rawURL)
	if name == "" {
		return Source{}, fmt.Errorf("укажите название")
	}
	if err := validateSourceURL(rawURL); err != nil {
		return Source{}, err
	}
	now := time.Now()
	src := Source{
		ID:        newSourceID(),
		Name:      name,
		URL:       rawURL,
		Enabled:   true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	s.setList(kind, append(s.list(kind), src))
	return src, nil
}

func (s *SourceStore) update(kind, id, name, rawURL string, enabled *bool) error {
	src := s.find(kind, id)
	if src == nil {
		return fmt.Errorf("источник не найден")
	}
	if strings.TrimSpace(name) != "" {
		src.Name = strings.TrimSpace(name)
	}
	if strings.TrimSpace(rawURL) != "" {
		if err := validateSourceURL(rawURL); err != nil {
			return err
		}
		src.URL = strings.TrimSpace(rawURL)
	}
	if enabled != nil {
		src.Enabled = *enabled
	}
	src.UpdatedAt = time.Now()
	return nil
}

func (s *SourceStore) remove(kind, id string) error {
	items := s.list(kind)
	kept := items[:0]
	found := false
	for _, item := range items {
		if item.ID == id {
			found = true
			continue
		}
		kept = append(kept, item)
	}
	if !found {
		return fmt.Errorf("источник не найден")
	}
	s.setList(kind, kept)
	return nil
}

func (s *SourceStore) enabled(kind string) []Source {
	var out []Source
	for _, item := range s.list(kind) {
		if item.Enabled && item.URL != "" {
			out = append(out, item)
		}
	}
	return out
}

func (s *SourceStore) urls() []string {
	var out []string
	for _, item := range append(append([]Source{}, s.Playlists...), s.EPGs...) {
		if item.URL != "" {
			out = append(out, item.URL)
		}
	}
	return out
}

func (s *SourceStore) publicView() map[string]any {
	return map[string]any{
		"playlists": publicSources(s.Playlists),
		"epgs":      publicSources(s.EPGs),
	}
}

func publicSources(items []Source) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, map[string]any{
			"id":        item.ID,
			"name":      item.Name,
			"enabled":   item.Enabled,
			"maskedUrl": maskSourceURL(item.URL),
			"lastOk":    formatTime(item.LastOK),
			"lastError": item.LastError,
			"updatedAt": formatTime(item.UpdatedAt),
		})
	}
	return out
}

func validateSourceURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return fmt.Errorf("некорректный URL")
	}
	switch u.Scheme {
	case "http", "https", "file":
		return nil
	default:
		return fmt.Errorf("нужен http, https или file URL")
	}
}

func maskSourceURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || raw == "" {
		return ""
	}
	if u.Scheme == "file" {
		return "file://…/" + filepath.Base(u.Path)
	}
	host := u.Host
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		return u.Scheme + "://" + host
	}
	if len(parts) == 1 {
		return u.Scheme + "://" + host + "/" + parts[0]
	}
	return u.Scheme + "://" + host + "/…/" + parts[len(parts)-1]
}

func epgChannelID(sourceID, channelID string) string {
	if sourceID == "" {
		return channelID
	}
	return sourceID + ":" + channelID
}

func splitEPGChannelID(id string) (string, string) {
	sourceID, channelID, ok := strings.Cut(id, ":")
	if !ok {
		return "", id
	}
	return sourceID, channelID
}
