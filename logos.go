package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxLogoBytes = 2 << 20
	logoTimeout  = 20 * time.Second
)

type logoCache struct {
	dir    string
	client *http.Client

	mu       sync.Mutex
	inflight map[string]*sync.WaitGroup
	sources  map[string]string // channel key -> source URL
	refs     map[string]int    // hashed file -> refcount
}

func newLogoCache(dir string) *logoCache {
	_ = os.MkdirAll(dir, 0o755)
	return &logoCache{
		dir: dir,
		client: &http.Client{
			Timeout: logoTimeout,
		},
		inflight: map[string]*sync.WaitGroup{},
		sources:  map[string]string{},
		refs:     map[string]int{},
	}
}

func logoHash(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return hex.EncodeToString(sum[:])
}

func (c *logoCache) pathFor(rawURL string) string {
	return filepath.Join(c.dir, logoHash(rawURL))
}

func (c *logoCache) typePath(rawURL string) string {
	return c.pathFor(rawURL) + ".type"
}

func (c *logoCache) SetSources(next map[string]string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	old := c.sources
	c.sources = next
	c.refs = map[string]int{}
	for _, src := range next {
		if src == "" {
			continue
		}
		c.refs[logoHash(src)]++
	}
	for key, src := range old {
		if src == "" {
			continue
		}
		if next[key] == src {
			continue
		}
		hash := logoHash(src)
		if c.refs[hash] == 0 {
			os.Remove(c.pathFor(src))
			os.Remove(c.typePath(src))
		}
	}
}

func (c *logoCache) Source(key string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sources[key]
}

func (c *logoCache) Has(rawURL string) bool {
	if rawURL == "" {
		return false
	}
	_, err := os.Stat(c.pathFor(rawURL))
	return err == nil
}

func (c *logoCache) Prefetch(urls []string) {
	seen := map[string]bool{}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, rawURL := range urls {
		if rawURL == "" || seen[rawURL] || c.Has(rawURL) {
			continue
		}
		seen[rawURL] = true
		wg.Add(1)
		sem <- struct{}{}
		go func(u string) {
			defer wg.Done()
			defer func() { <-sem }()
			_, _, _ = c.Fetch(u)
		}(rawURL)
	}
	wg.Wait()
}

func (c *logoCache) Serve(w http.ResponseWriter, r *http.Request, key string) {
	src := c.Source(key)
	if src == "" {
		http.NotFound(w, r)
		return
	}
	data, ctype, err := c.Fetch(src)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if ctype == "" {
		ctype = "image/png"
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (c *logoCache) Fetch(rawURL string) ([]byte, string, error) {
	if rawURL == "" {
		return nil, "", fmt.Errorf("empty logo url")
	}
	path := c.pathFor(rawURL)
	if data, err := os.ReadFile(path); err == nil {
		ctype, _ := os.ReadFile(c.typePath(rawURL))
		return data, strings.TrimSpace(string(ctype)), nil
	}

	c.mu.Lock()
	if wait, ok := c.inflight[rawURL]; ok {
		c.mu.Unlock()
		wait.Wait()
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, "", err
		}
		ctype, _ := os.ReadFile(c.typePath(rawURL))
		return data, strings.TrimSpace(string(ctype)), nil
	}
	wg := &sync.WaitGroup{}
	wg.Add(1)
	c.inflight[rawURL] = wg
	c.mu.Unlock()

	defer func() {
		c.mu.Lock()
		delete(c.inflight, rawURL)
		c.mu.Unlock()
		wg.Done()
	}()

	data, ctype, err := c.download(rawURL)
	if err != nil {
		return nil, "", err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return nil, "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return nil, "", err
	}
	_ = os.WriteFile(c.typePath(rawURL), []byte(ctype), 0o644)
	return data, ctype, nil
}

func (c *logoCache) download(rawURL string) ([]byte, string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", err
	}
	switch u.Scheme {
	case "file":
		data, err := os.ReadFile(u.Path)
		if err != nil {
			return nil, "", err
		}
		if len(data) > maxLogoBytes {
			return nil, "", fmt.Errorf("logo too large")
		}
		ctype := http.DetectContentType(data)
		if !strings.HasPrefix(ctype, "image/") {
			return nil, "", fmt.Errorf("not an image")
		}
		return data, ctype, nil
	case "http", "https":
	default:
		return nil, "", fmt.Errorf("unsupported logo scheme")
	}

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", "epgbridge/1.0")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, "", fmt.Errorf("http %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxLogoBytes+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxLogoBytes {
		return nil, "", fmt.Errorf("logo too large")
	}
	ctype := resp.Header.Get("Content-Type")
	if ctype == "" || !strings.HasPrefix(strings.ToLower(ctype), "image/") {
		ctype = http.DetectContentType(data)
	}
	if !strings.HasPrefix(strings.ToLower(ctype), "image/") {
		return nil, "", fmt.Errorf("not an image")
	}
	if i := strings.Index(ctype, ";"); i >= 0 {
		ctype = strings.TrimSpace(ctype[:i])
	}
	return data, ctype, nil
}
