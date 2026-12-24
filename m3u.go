package main

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
)

type playlistEntry struct {
	Name     string
	URL      string
	Group    string
	Duration string
	TvgRec   string
	TvgID    string
	TvgName  string
	TvgChno  string
	Logo     string
	Extras   []string
}

type playlist struct {
	Header string
	Items  []playlistEntry
}

func parseM3U(r io.Reader) (playlist, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var out playlist
	var pending *playlistEntry
	var pendingGroup string
	var extras []string

	flushPending := func() {
		if pending == nil {
			return
		}
		if pending.Group == "" {
			pending.Group = pendingGroup
		}
		pending.Extras = extras
		out.Items = append(out.Items, *pending)
		pending = nil
		pendingGroup = ""
		extras = nil
	}

	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" {
			continue
		}
		switch {
		case strings.HasPrefix(line, "#EXTM3U"):
			out.Header = line
		case strings.HasPrefix(line, "#EXTINF:"):
			flushPending()
			entry := parseExtInf(line)
			pending = &entry
		case strings.HasPrefix(line, "#EXTGRP:"):
			pendingGroup = strings.TrimSpace(strings.TrimPrefix(line, "#EXTGRP:"))
			if pending != nil && pending.Group == "" {
				pending.Group = pendingGroup
			}
		case strings.HasPrefix(line, "#"):
			if pending != nil {
				extras = append(extras, line)
			}
		default:
			if pending == nil {
				pending = &playlistEntry{Name: line, Duration: "-1"}
			}
			pending.URL = line
			flushPending()
		}
	}
	if err := sc.Err(); err != nil {
		return playlist{}, err
	}
	flushPending()
	if len(out.Items) == 0 {
		return playlist{}, fmt.Errorf("playlist has no channels")
	}
	return out, nil
}

func parseExtInf(line string) playlistEntry {
	body := strings.TrimPrefix(line, "#EXTINF:")
	duration, rest, _ := strings.Cut(body, " ")
	if duration == body {
		duration, rest, _ = strings.Cut(body, ",")
		if rest != "" {
			return playlistEntry{Duration: strings.TrimSpace(duration), Name: strings.TrimSpace(rest)}
		}
	}

	attrs, name := splitExtInf(rest)
	entry := playlistEntry{
		Duration: strings.TrimSpace(duration),
		Name:     name,
		TvgID:    attrs["tvg-id"],
		TvgName:  attrs["tvg-name"],
		TvgChno:  attrs["tvg-chno"],
		Logo:     attrs["tvg-logo"],
		Group:    attrs["group-title"],
		TvgRec:   attrs["tvg-rec"],
	}
	if entry.Duration == "" {
		entry.Duration = "-1"
	}
	return entry
}

func splitExtInf(rest string) (map[string]string, string) {
	attrs := map[string]string{}
	inQuote := false
	comma := -1
	for i, r := range rest {
		switch r {
		case '"':
			inQuote = !inQuote
		case ',':
			if !inQuote {
				comma = i
			}
		}
		if comma >= 0 {
			break
		}
	}
	attrPart := rest
	name := ""
	if comma >= 0 {
		attrPart = rest[:comma]
		name = strings.TrimSpace(rest[comma+1:])
	}
	for _, pair := range scanAttrs(attrPart) {
		attrs[pair[0]] = pair[1]
	}
	return attrs, name
}

func scanAttrs(s string) [][2]string {
	var out [][2]string
	i := 0
	for i < len(s) {
		for i < len(s) && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= len(s) {
			break
		}
		keyStart := i
		for i < len(s) && s[i] != '=' && !unicode.IsSpace(rune(s[i])) {
			i++
		}
		key := strings.ToLower(s[keyStart:i])
		for i < len(s) && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= len(s) || s[i] != '=' {
			continue
		}
		i++
		for i < len(s) && unicode.IsSpace(rune(s[i])) {
			i++
		}
		if i >= len(s) {
			break
		}
		var val string
		if s[i] == '"' {
			i++
			start := i
			for i < len(s) && s[i] != '"' {
				i++
			}
			val = s[start:i]
			if i < len(s) {
				i++
			}
		} else {
			start := i
			for i < len(s) && !unicode.IsSpace(rune(s[i])) {
				i++
			}
			val = s[start:i]
		}
		if key != "" {
			out = append(out, [2]string{key, val})
		}
	}
	return out
}

func writeM3U(w io.Writer, items []playlistEntry, epgURL string) error {
	bw := bufio.NewWriter(w)
	if _, err := fmt.Fprintf(bw, "#EXTM3U url-tvg=%q x-tvg-url=%q\n", epgURL, epgURL); err != nil {
		return err
	}
	for _, item := range items {
		duration := item.Duration
		if duration == "" {
			duration = "-1"
		}
		if _, err := fmt.Fprintf(bw, "#EXTINF:%s", duration); err != nil {
			return err
		}
		writeAttr(bw, "tvg-id", item.TvgID)
		writeAttr(bw, "tvg-name", firstNonEmpty(item.TvgName, item.Name))
		writeAttr(bw, "tvg-logo", item.Logo)
		writeAttr(bw, "group-title", item.Group)
		writeAttr(bw, "tvg-chno", item.TvgChno)
		writeAttr(bw, "tvg-rec", item.TvgRec)
		if days := archiveDays(item.TvgRec); days > 0 {
			writeAttr(bw, "catchup", "append")
			writeAttr(bw, "catchup-source", "?utc={utc}&lutc={lutc}")
			writeAttr(bw, "catchup-days", strconv.Itoa(days))
		}
		if _, err := fmt.Fprintf(bw, ",%s\n", item.Name); err != nil {
			return err
		}
		if item.Group != "" {
			if _, err := fmt.Fprintf(bw, "#EXTGRP:%s\n", item.Group); err != nil {
				return err
			}
		}
		for _, extra := range item.Extras {
			if strings.HasPrefix(extra, "#EXTGRP:") {
				continue
			}
			if _, err := fmt.Fprintf(bw, "%s\n", extra); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(bw, "%s\n", item.URL); err != nil {
			return err
		}
	}
	return bw.Flush()
}

// archiveDays turns the provider's tvg-rec value into an archive depth in days.
// tvg-rec="0" (or empty/invalid) means no archive; tvg-rec="1" marks an archive
// of unknown depth, so it is treated as one day.
func archiveDays(tvgRec string) int {
	n, err := strconv.Atoi(strings.TrimSpace(tvgRec))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func writeAttr(w *bufio.Writer, key, value string) {
	if value == "" {
		return
	}
	fmt.Fprintf(w, " %s=%q", key, value)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
