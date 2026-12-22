package main

import (
	"strings"
	"unicode"
)

type nameIndex struct {
	exact    map[string]epgChannel
	fold     map[string][]epgChannel
	byID     map[string]epgChannel
	channels []epgChannel
}

func buildNameIndex(channels []epgChannel) nameIndex {
	idx := nameIndex{
		exact:    map[string]epgChannel{},
		fold:     map[string][]epgChannel{},
		byID:     map[string]epgChannel{},
		channels: channels,
	}
	for _, ch := range channels {
		idx.byID[ch.ID] = ch
		for _, name := range ch.Names {
			if _, exists := idx.exact[name]; !exists {
				idx.exact[name] = ch
			}
			key := foldName(name)
			idx.fold[key] = appendUniqueChannel(idx.fold[key], ch)
		}
	}
	return idx
}

func lookupChannel(idx nameIndex, name string) (epgChannel, bool) {
	if name == "" {
		return epgChannel{}, false
	}
	if ch, ok := idx.exact[name]; ok {
		return ch, true
	}
	cands := idx.fold[foldName(name)]
	if len(cands) == 1 {
		return cands[0], true
	}
	return epgChannel{}, false
}

func foldName(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.ReplaceAll(s, "ё", "е")
	var b strings.Builder
	prevSpace := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return b.String()
}

func appendUniqueChannel(list []epgChannel, ch epgChannel) []epgChannel {
	for _, existing := range list {
		if existing.ID == ch.ID {
			return list
		}
	}
	return append(list, ch)
}

func searchEPGChannels(channels []epgChannel, query string, limit int) []epgChannel {
	query = strings.TrimSpace(query)
	if query == "" || limit <= 0 {
		return nil
	}
	folded := foldName(query)
	var exact, prefix, contains []epgChannel
	seen := map[string]bool{}
	add := func(dst *[]epgChannel, ch epgChannel) {
		if seen[ch.ID] {
			return
		}
		seen[ch.ID] = true
		*dst = append(*dst, ch)
	}
	for _, ch := range channels {
		if ch.ID == query {
			add(&exact, ch)
			continue
		}
		matchedExact, matchedPrefix, matchedContains := false, false, false
		for _, name := range ch.Names {
			fn := foldName(name)
			switch {
			case fn == folded:
				matchedExact = true
			case strings.HasPrefix(fn, folded):
				matchedPrefix = true
			case strings.Contains(fn, folded):
				matchedContains = true
			}
		}
		switch {
		case matchedExact:
			add(&exact, ch)
		case matchedPrefix:
			add(&prefix, ch)
		case matchedContains:
			add(&contains, ch)
		}
	}
	out := append(exact, prefix...)
	out = append(out, contains...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
