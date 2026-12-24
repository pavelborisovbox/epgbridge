package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

func (k *kinoClient) manifest(body io.Reader, base *url.URL, prefix string) ([]byte, error) {
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	text := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
	if err != nil || len(data) > limit || !strings.HasPrefix(text, "#EXTM3U") {
		return nil, errors.New("некорректный HLS")
	}
	token := k.token()
	local := func(ref string) string {
		target, err := base.Parse(ref)
		if err != nil || !validStreamURL(target.String()) {
			return ""
		}
		ext := strings.ToLower(path.Ext(target.Path))
		switch ext {
		case ".m3u8", ".mp4", ".ts", ".m4s", ".m4a", ".m4v", ".cmfv", ".cmfa", ".aac", ".vtt", ".webvtt", ".key":
		default:
			ext = ""
		}
		return prefix + k.links.put(target.String()) + ext
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			line = hlsURI.ReplaceAllStringFunc(line, func(attr string) string {
				return `URI="` + local(attr[5:len(attr)-1]) + `"`
			})
		} else if line != "" {
			line = local(line)
		}
		lines[i] = line
	}
	result := strings.Join(lines, "\n")
	if token != "" && strings.Contains(result, token) {
		return nil, errors.New("не удалось скрыть токен HLS")
	}
	return []byte(result), nil
}

func (k *kinoClient) play(w http.ResponseWriter, r *http.Request, kind, id string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	raw := ""
	switch {
	case kind == "kinopub":
		raw = k.links.get(id)
	case kind == "live":
		raw = k.snapshot().live[id]
	case kind == "movie":
		stream, err := k.movieStream(id)
		if err != nil {
			http.Error(w, "stream unavailable", http.StatusBadGateway)
			return
		}
		raw = stream
	case kind == "series":
		stream, err := k.episodeStream(id)
		if err != nil {
			http.Error(w, "stream unavailable", http.StatusBadGateway)
			return
		}
		raw = stream
	}
	if raw == "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(k.ctx, cancel)()
	req, err := http.NewRequestWithContext(ctx, r.Method, raw, nil)
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	if req.URL.Scheme+"://"+req.URL.Host == k.origin {
		req.Header.Set("Authorization", "Bearer "+k.token())
	}
	if value := r.Header.Get("Range"); value != "" && !strings.HasSuffix(req.URL.Path, ".m3u8") {
		req.Header.Set("Range", value)
	}
	resp, err := k.media.Do(req)
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	reader := bufio.NewReader(resp.Body)
	typ := strings.ToLower(resp.Header.Get("Content-Type"))
	hls := strings.Contains(typ, "mpegurl") || strings.HasSuffix(resp.Request.URL.Path, ".m3u8")
	if r.Method == http.MethodGet && !hls {
		first, _ := reader.Peek(7)
		hls = string(first) == "#EXTM3U"
	}
	if hls {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		if r.Method == http.MethodHead {
			return
		}
		_, user, pass, _, _ := parsePlaybackPath(r.URL.Path)
		prefix := "/kinopub/" + url.PathEscape(user) + "/" + url.PathEscape(pass) + "/"
		body, err := k.manifest(reader, resp.Request.URL, prefix)
		if err != nil {
			http.Error(w, "invalid playlist", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(body)
		return
	}
	if strings.HasPrefix(typ, "text/html") || strings.Contains(typ, "json") {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	for _, key := range []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges"} {
		if value := resp.Header.Get(key); value != "" {
			w.Header().Set(key, value)
		}
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodGet {
		_, _ = io.Copy(w, reader)
	}
}
