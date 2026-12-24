package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Only the portal and the manifests it returns can introduce media URLs.
// Check the resolved address on every new connection, including redirects.
func newUspehMediaClient() *http.Client {
	dialer := net.Dialer{Timeout: 12 * time.Second}
	dialer.Control = func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		ip := ap.Addr().Unmap()
		if err != nil || !ip.IsGlobalUnicast() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip) {
			return errors.New("недопустимый адрес потока")
		}
		return nil
	}
	return &http.Client{
		Transport: &http.Transport{
			DialContext: dialer.DialContext, TLSHandshakeTimeout: 12 * time.Second,
			ResponseHeaderTimeout: 30 * time.Second, IdleConnTimeout: 45 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			req.Header.Del("Authorization")
			req.Header.Del("Referer")
			if len(via) >= 6 || req.URL.User != nil {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

// A bounded index keeps signed segment URLs out of Lume and its logs.
type uspehLinks struct {
	mu    sync.Mutex
	urls  map[string]string
	order []string
	pos   int
}

func (l *uspehLinks) clear() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.urls, l.order, l.pos = nil, nil, 0
}

func (l *uspehLinks) get(key string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.urls[key]
}

func (l *uspehLinks) put(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	key := hex.EncodeToString(sum[:16])
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.urls == nil {
		l.urls = make(map[string]string)
	}
	if _, ok := l.urls[key]; !ok {
		if len(l.order) < 32768 {
			l.order = append(l.order, key)
		} else {
			delete(l.urls, l.order[l.pos])
			l.order[l.pos] = key
			l.pos = (l.pos + 1) % len(l.order)
		}
		l.urls[key] = raw
	}
	return key
}

var hlsURI = regexp.MustCompile(`URI="([^"]+)"`)

func (u *uspehClient) manifest(body io.Reader, base *url.URL, prefix string) ([]byte, error) {
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil || len(data) > limit || !bytes.HasPrefix(data, []byte("#EXTM3U")) {
		return nil, errors.New("некорректный HLS")
	}
	local := func(ref string) string {
		target, err := base.Parse(ref)
		if err != nil || !validStreamURL(target.String()) {
			return ""
		}
		ext := strings.ToLower(path.Ext(target.Path))
		switch ext {
		case ".m3u8", ".mp4", ".ts", ".m4s", ".aac", ".vtt", ".key":
		default:
			ext = ""
		}
		return prefix + u.links.put(target.String()) + ext
	}
	lines := strings.Split(string(data), "\n")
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
	if strings.Contains(result, u.token) {
		return nil, errors.New("не удалось скрыть токен HLS")
	}
	return []byte(result), nil
}

func (u *uspehClient) play(w http.ResponseWriter, r *http.Request, kind, id string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	data := u.snapshot()
	raw := data.stream(kind, id)
	if kind == "uspeh" && len(data.channels) > 0 {
		raw = u.links.get(id)
	}
	if raw == "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(u.ctx, cancel)()
	req, err := http.NewRequestWithContext(ctx, r.Method, raw, nil)
	if err != nil {
		http.Error(w, "stream unavailable", http.StatusBadGateway)
		return
	}
	if req.URL.Scheme+"://"+req.URL.Host == u.origin {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}
	if value := r.Header.Get("Range"); value != "" && !strings.HasSuffix(req.URL.Path, ".m3u8") {
		req.Header.Set("Range", value)
	}
	resp, err := u.media.Do(req)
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
		prefix := "/uspeh/" + url.PathEscape(user) + "/" + url.PathEscape(pass) + "/"
		body, err := u.manifest(reader, resp.Request.URL, prefix)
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
