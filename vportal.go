package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var portalLinkRE = regexp.MustCompile(`(?i)^portal::(?:\[|%5b)key:([^\[\]\s<>"\\]{1,1000}?)(?:\]|%5d)(https?:\/\/[^\s<>"\\]+)$`)

type portalLink struct {
	Key string
	URL string
}

type portalClient struct {
	link   portalLink
	client *http.Client
}

type portalPage struct {
	Type     string            `json:"type"`
	Count    int               `json:"count"`
	Items    []portalItem      `json:"items"`
	HasMore  bool              `json:"has_more"`
	HasMore2 bool              `json:"hasMore"`
	Total    int               `json:"total"`
	URL      string            `json:"url"`
	Variants map[string]string `json:"variants"`
	Title    string            `json:"title"`
	Year     flexString        `json:"year"`
	Duration flexString        `json:"duration"`
	Plot     string            `json:"description"`
	Img      string            `json:"img"`
	ImgLR    string            `json:"imglr"`
	FID      flexString        `json:"fid"`
	PFID     flexString        `json:"pfid"`
	AgeLimit flexString        `json:"agelimit"`
}

type portalItem struct {
	Type        string         `json:"type"`
	Title       string         `json:"title"`
	Year        flexString     `json:"year"`
	Duration    flexString     `json:"duration"`
	Description string         `json:"description"`
	Img         string         `json:"img"`
	ImgLR       string         `json:"imglr"`
	URL         string         `json:"url"`
	FID         flexString     `json:"fid"`
	AgeLimit    flexString     `json:"agelimit"`
	Request     map[string]any `json:"request"`
}

type flexString string

func (s *flexString) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*s = ""
		return nil
	}
	if data[0] == '"' {
		var v string
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		*s = flexString(v)
		return nil
	}
	*s = flexString(string(data))
	return nil
}

func (s flexString) String() string { return string(s) }

func parsePortalLink(value string) (portalLink, error) {
	link := strings.TrimSpace(value)
	if link == "" {
		return portalLink{}, fmt.Errorf("portal link is empty")
	}
	if strings.ContainsAny(link, "\x00\r\n") {
		return portalLink{}, fmt.Errorf("portal link is invalid")
	}
	match := portalLinkRE.FindStringSubmatch(link)
	if match == nil {
		return portalLink{}, fmt.Errorf("portal link must look like portal::[key:...]http://host/api/v1/")
	}
	endpoint := match[2]
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return portalLink{}, fmt.Errorf("portal url is invalid")
	}
	if parsed.User != nil || parsed.Fragment != "" {
		return portalLink{}, fmt.Errorf("portal url is invalid")
	}
	return portalLink{Key: match[1], URL: endpoint}, nil
}

func newPortalClient(link portalLink, client *http.Client) *portalClient {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &portalClient{link: link, client: client}
}

func (c *portalClient) call(ctx context.Context, params map[string]any) (*portalPage, error) {
	body := copyParams(params)
	body["app"] = "ott-play"
	body["key"] = c.link.Key
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.link.URL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "OTT-play-FOSS/1.0")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("portal request failed")
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("portal response read failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("portal http %d", resp.StatusCode)
	}
	var page portalPage
	if err := json.Unmarshal(payload, &page); err != nil {
		return nil, fmt.Errorf("portal returned invalid json")
	}
	if page.Type == "error" {
		return nil, fmt.Errorf("portal returned error")
	}
	return &page, nil
}

func (c *portalClient) listAll(ctx context.Context, params map[string]any) ([]portalItem, int, error) {
	req := copyParams(params)
	if asInt(req["limit"]) <= 0 {
		req["limit"] = 300
	}
	if _, ok := req["offset"]; !ok {
		req["offset"] = 0
	}
	var all []portalItem
	seen := map[string]bool{}
	total := 0
	for pageNum := 0; pageNum < 10000; pageNum++ {
		page, err := c.call(ctx, req)
		if err != nil {
			return nil, 0, err
		}
		if page.Count > total {
			total = page.Count
		}
		if page.Total > total {
			total = page.Total
		}
		var next *portalItem
		added := 0
		for i := range page.Items {
			item := page.Items[i]
			if item.Type == "next" {
				cp := item
				next = &cp
				continue
			}
			if item.Type != "stream" && item.Type != "category" && item.Type != "multistream" {
				continue
			}
			all = append(all, item)
			added++
		}
		sig := fmt.Sprintf("%v:%v:%d", req["offset"], req["limit"], added)
		if seen[sig] {
			break
		}
		seen[sig] = true
		if next == nil {
			if page.HasMore || page.HasMore2 || (total > 0 && len(all) < total) {
				return nil, 0, fmt.Errorf("portal page is missing next cursor")
			}
			break
		}
		merged := copyParams(req)
		for k, v := range next.Request {
			merged[k] = v
		}
		if asInt(merged["limit"]) <= 0 {
			merged["limit"] = asInt(req["limit"])
			if asInt(merged["limit"]) <= 0 {
				merged["limit"] = 300
			}
		}
		if _, ok := next.Request["offset"]; !ok {
			merged["offset"] = asInt(req["offset"]) + added
		}
		if asInt(merged["offset"]) <= asInt(req["offset"]) {
			break
		}
		req = merged
		if added == 0 {
			break
		}
		if len(all) >= 200000 {
			break
		}
	}
	if total == 0 {
		total = len(all)
	}
	return all, total, nil
}

func (c *portalClient) resolve(ctx context.Context, fid string) (string, *portalPage, error) {
	id, err := strconv.Atoi(strings.TrimSpace(fid))
	params := map[string]any{"cmd": "flick"}
	if err == nil {
		params["fid"] = id
	} else {
		params["fid"] = fid
	}
	page, err := c.call(ctx, params)
	if err != nil {
		return "", nil, err
	}
	if u := pickStreamURL(page); u != "" {
		return u, page, nil
	}
	return "", page, fmt.Errorf("portal did not return a stream url")
}

func pickStreamURL(page *portalPage) string {
	if page == nil {
		return ""
	}
	if validStreamURL(page.URL) {
		if page.Variants != nil {
			if auto := page.Variants["auto"]; validStreamURL(auto) {
				return auto
			}
		}
		return page.URL
	}
	if page.Variants == nil {
		return ""
	}
	for _, key := range []string{"auto", "1080", "720", "2160"} {
		if validStreamURL(page.Variants[key]) {
			return page.Variants[key]
		}
	}
	for _, u := range page.Variants {
		if validStreamURL(u) {
			return u
		}
	}
	return ""
}

func validStreamURL(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" && parsed.User == nil
}

func copyParams(src map[string]any) map[string]any {
	out := make(map[string]any, len(src)+2)
	for k, v := range src {
		if k == "key" || k == "app" {
			continue
		}
		out[k] = v
	}
	return out
}

func asInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	default:
		return 0
	}
}

func itemFID(item portalItem) string {
	if item.FID.String() != "" {
		return item.FID.String()
	}
	if item.Request != nil {
		if v, ok := item.Request["fid"]; ok {
			return strings.TrimSpace(fmt.Sprint(v))
		}
		if v, ok := item.Request["id"]; ok {
			return strings.TrimSpace(fmt.Sprint(v))
		}
	}
	return ""
}

func artworkURL(base, img, imglr string) string {
	for _, value := range []string{img, imglr} {
		value = strings.TrimSpace(value)
		if value == "" || strings.Contains(value, "\\") || strings.HasPrefix(strings.ToLower(value), "javascript:") {
			continue
		}
		if validStreamURL(value) {
			return value
		}
		ref, err := url.Parse(base)
		if err != nil {
			continue
		}
		rel, err := url.Parse(value)
		if err != nil {
			continue
		}
		resolved := ref.ResolveReference(rel)
		if validStreamURL(resolved.String()) {
			return resolved.String()
		}
	}
	return ""
}
