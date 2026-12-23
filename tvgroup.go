package main

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

var (
	tvSeasonEpisodeRE  = regexp.MustCompile(`(?i)\(\s*сезон\s*(\d{1,2})\s*,\s*выпуск\s*(\d{1,4})\s*\)`)
	tvSeasonEpisode2RE = regexp.MustCompile(`(?i)(\d{1,2})\s*сезон\s+(\d{1,4})\s*выпуск`)
	tvSeasonRE         = regexp.MustCompile(`(?i)(?:сезон|season)\s*(\d{1,4})`)
	tvEpisodeRE        = regexp.MustCompile(`(?i)(?:выпуск|эпизод|серия|часть|день)\s*0*(\d{1,4})`)
	tvEpisodePrefixRE  = regexp.MustCompile(`(?i)(?:^|[\s.:,\-–—])0*(\d{1,4})(?:\s*-\s*[а-яё]+)?\s*(?:выпуск|эпизод|серия)`)
	tvDateTailRE       = regexp.MustCompile(`\s+\d{1,2}\.\d{1,2}\.\d{2,4}.*$`)
	tvYearTailRE       = regexp.MustCompile(`[\s.:,\-–—«»"]*((?:19|20)\d{2})\s*$`)
	tvSpaceRE          = regexp.MustCompile(`\s+`)
	tvQuoteRE          = regexp.MustCompile(`[«»„“”"]`)
)

type tvCard struct {
	Title   string
	Season  int
	Episode int
}

func isTVCategory(title string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(title)), "телепередач")
}

func parseTVCard(name string) tvCard {
	raw := strings.TrimSpace(name)
	title := raw
	card := tvCard{Title: raw}

	if m := tvSeasonEpisodeRE.FindStringSubmatch(title); len(m) == 3 {
		card.Season, _ = strconv.Atoi(m[1])
		card.Episode, _ = strconv.Atoi(m[2])
		title = tvSeasonEpisodeRE.ReplaceAllString(title, " ")
	}
	if m := tvSeasonEpisode2RE.FindStringSubmatch(title); len(m) == 3 {
		if card.Season == 0 {
			card.Season, _ = strconv.Atoi(m[1])
		}
		if card.Episode == 0 {
			card.Episode, _ = strconv.Atoi(m[2])
		}
		title = tvSeasonEpisode2RE.ReplaceAllString(title, " ")
	}
	if m := tvEpisodeRE.FindStringSubmatch(title); len(m) == 2 && card.Episode == 0 {
		card.Episode, _ = strconv.Atoi(m[1])
		title = tvEpisodeRE.ReplaceAllString(title, " ")
	}
	if m := tvEpisodePrefixRE.FindStringSubmatch(title); len(m) == 2 && card.Episode == 0 {
		card.Episode, _ = strconv.Atoi(m[1])
		title = tvEpisodePrefixRE.ReplaceAllString(title, " ")
	}
	if m := tvSeasonRE.FindStringSubmatch(title); len(m) == 2 && card.Season == 0 {
		card.Season, _ = strconv.Atoi(m[1])
		title = tvSeasonRE.ReplaceAllString(title, " ")
	}
	title = tvDateTailRE.ReplaceAllString(title, "")
	title = tvYearTailRE.ReplaceAllString(title, "")
	title = tvQuoteRE.ReplaceAllString(title, "")
	title = strings.TrimSpace(tvSpaceRE.ReplaceAllString(title, " "))
	title = strings.Trim(title, " .-–—,:;/")
	if title == "" {
		title = raw
		card.Season, card.Episode = 0, 0
	}
	card.Title = title
	return card
}

func tvGroupKey(title string) string {
	return normalizeSeriesTitle(title)
}

func tvPrefixAllowed(prefix string) bool {
	key := tvGroupKey(prefix)
	switch key {
	case "", "bbc", "bbc horizon", "ввс", "нг", "ng":
		return key == "bbc horizon"
	}
	if len([]rune(key)) < 6 {
		return false
	}
	parts := strings.Fields(key)
	if len(parts) == 0 {
		return false
	}
	last := parts[len(parts)-1]
	if len(last) == 4 && (strings.HasPrefix(last, "19") || strings.HasPrefix(last, "20")) {
		return true
	}
	if len(last) > 0 && last[0] >= '0' && last[0] <= '9' {
		return false
	}
	return !tvEpisodeWord(last)
}

func tvEpisodeWord(rest string) bool {
	rest = strings.TrimSpace(tvGroupKey(rest))
	if rest == "" {
		return false
	}
	for _, prefix := range []string{"выпуск", "серия", "серии", "сезон", "день", "часть", "эпизод", "финал", "гала", "лучш", "показательн", "полуфинал", "четверть", "игра"} {
		if rest == prefix || strings.HasPrefix(rest, prefix) {
			return true
		}
	}
	return false
}

func tvSepLen(title string, i int) int {
	rest := title[i:]
	switch {
	case strings.HasPrefix(rest, ". "):
		return 2
	case strings.HasPrefix(rest, " / "):
		return 3
	case strings.HasPrefix(rest, " - "), strings.HasPrefix(rest, " – "), strings.HasPrefix(rest, " — "):
		return 3
	case strings.HasPrefix(rest, ": "):
		return 2
	case strings.HasPrefix(rest, ":"):
		return 1
	case strings.HasPrefix(rest, "."):
		if i+1 < len(title) && title[i+1] >= '0' && title[i+1] <= '9' {
			return 0
		}
		return 1
	}
	return 0
}

func tvCollectPrefixes(title string) []string {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(prefix string) {
		prefix = strings.TrimSpace(strings.Trim(prefix, " .-–—,:;/"))
		key := tvGroupKey(prefix)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, prefix)
	}
	for i := 0; i < len(title); i++ {
		if tvSepLen(title, i) == 0 || i == 0 {
			continue
		}
		add(title[:i])
	}
	return out
}

type tvPrepared struct {
	item     series
	card     tvCard
	titleKey string
	nameKey  string
	keys     map[string]bool
}

func tvFoldRune(r rune) rune {
	r = unicode.ToLower(r)
	if r == 'ё' {
		return 'е'
	}
	return r
}

func tvEpisodeContinuation(rest string) bool {
	rest = strings.TrimSpace(tvGroupKey(rest))
	if rest == "" {
		return true
	}
	if rest[0] >= '0' && rest[0] <= '9' {
		return true
	}
	for _, prefix := range []string{"выпуск", "серия", "серии", "сезон", "день", "часть", "эпизод", "финал", "гала", "лучш", "показательн", "полуфинал", "четверть", "игра"} {
		if rest == prefix || strings.HasPrefix(rest, prefix) {
			return true
		}
	}
	return false
}

func tvTitleKeys(item series, card tvCard) map[string]bool {
	seen := map[string]bool{}
	add := func(cand string, requireAllowed bool) {
		key := tvGroupKey(cand)
		if key == "" || seen[key] {
			return
		}
		if requireAllowed && !tvPrefixAllowed(cand) {
			return
		}
		seen[key] = true
	}
	for _, prefix := range tvCollectPrefixes(item.Name) {
		add(prefix, true)
	}
	for _, prefix := range tvCollectPrefixes(card.Title) {
		add(prefix, true)
	}
	return seen
}

func prepareTVItems(items []series) []tvPrepared {
	out := make([]tvPrepared, 0, len(items))
	for _, item := range items {
		card := parseTVCard(item.Name)
		out = append(out, tvPrepared{
			item:     item,
			card:     card,
			titleKey: tvGroupKey(card.Title),
			nameKey:  tvGroupKey(item.Name),
			keys:     tvTitleKeys(item, card),
		})
	}
	return out
}

func tvPreparedMatches(item tvPrepared, key string) bool {
	if key == "" {
		return false
	}
	if item.keys[key] {
		return true
	}
	for _, cand := range []string{item.titleKey, item.nameKey} {
		if cand == key {
			return true
		}
		if strings.HasPrefix(cand, key+" ") && tvEpisodeContinuation(cand[len(key)+1:]) {
			return true
		}
	}
	return false
}

func tvPrefixCounts(items []tvPrepared) map[string]int {
	candidates := map[string]bool{}
	for _, item := range items {
		for key := range item.keys {
			candidates[key] = true
		}
	}
	counts := map[string]int{}
	for _, item := range items {
		for key := range candidates {
			if tvPreparedMatches(item, key) {
				counts[key]++
			}
		}
	}
	return counts
}

func tvAssignKey(item tvPrepared, counts map[string]int) string {
	bestKey := ""
	bestLen := -1
	bestCount := 0
	for key, n := range counts {
		if n < 2 || !tvPrefixAllowed(key) || !tvPreparedMatches(item, key) {
			continue
		}
		l := len([]rune(key))
		if l > bestLen || (l == bestLen && n > bestCount) {
			bestKey, bestLen, bestCount = key, l, n
		}
	}
	if bestKey != "" {
		return bestKey
	}
	if item.titleKey != "" {
		return item.titleKey
	}
	return item.item.ID
}

func tvSepRune(r rune) bool {
	return strings.ContainsRune(" .-–—,:;/", r)
}

func tvSharedPrefix(left, right string) string {
	lr, rr := []rune(left), []rune(right)
	i, j := 0, 0
	var shared []rune
	for i < len(lr) && j < len(rr) {
		if tvSepRune(lr[i]) && tvSepRune(rr[j]) {
			for i < len(lr) && tvSepRune(lr[i]) {
				shared = append(shared, lr[i])
				i++
			}
			for j < len(rr) && tvSepRune(rr[j]) {
				j++
			}
			continue
		}
		if tvFoldRune(lr[i]) != tvFoldRune(rr[j]) {
			break
		}
		shared = append(shared, lr[i])
		i++
		j++
	}
	out := string(shared)
	if i < len(lr) && j < len(rr) && tvWordRune(lr[i]) && tvWordRune(rr[j]) {
		if cut := strings.LastIndexAny(out, " .-–—,:;/"); cut >= 0 {
			out = out[:cut]
		}
	}
	return strings.TrimSpace(strings.Trim(out, " .-–—,:;/"))
}

func tvWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func tvMemberHasPrefix(item series, prefix string) bool {
	key := tvGroupKey(prefix)
	if key == "" {
		return false
	}
	card := parseTVCard(item.Name)
	prepared := tvPrepared{
		item:     item,
		card:     card,
		titleKey: tvGroupKey(card.Title),
		nameKey:  tvGroupKey(item.Name),
		keys:     tvTitleKeys(item, card),
	}
	return tvPreparedMatches(prepared, key)
}

func tvGroupedName(members []series) string {
	if len(members) == 0 {
		return ""
	}
	if len(members) == 1 {
		return members[0].Name
	}
	best := ""
	seen := map[string]bool{}
	var cands []string
	addCand := func(prefix string) {
		key := tvGroupKey(prefix)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		cands = append(cands, prefix)
	}
	for _, item := range members {
		card := parseTVCard(item.Name)
		for _, prefix := range tvCollectPrefixes(item.Name) {
			addCand(prefix)
		}
		for _, prefix := range tvCollectPrefixes(card.Title) {
			addCand(prefix)
		}
		if title := card.Title; title != "" {
			extended := false
			titleKey := tvGroupKey(title)
			for _, other := range members {
				otherKey := tvGroupKey(parseTVCard(other.Name).Title)
				if otherKey != titleKey && tvMemberHasPrefix(other, title) {
					extended = true
					break
				}
			}
			if extended {
				addCand(title)
			}
		}
	}
	for _, prefix := range cands {
		if !tvPrefixAllowed(prefix) {
			continue
		}
		ok := true
		for _, item := range members {
			if !tvMemberHasPrefix(item, prefix) {
				ok = false
				break
			}
		}
		if ok && len([]rune(tvGroupKey(prefix))) > len([]rune(tvGroupKey(best))) {
			best = prefix
		}
	}
	if best != "" {
		return best
	}
	name := parseTVCard(members[0].Name).Title
	for _, item := range members[1:] {
		name = tvSharedPrefix(name, parseTVCard(item.Name).Title)
	}
	if len([]rune(tvGroupKey(name))) < 3 {
		return parseTVCard(members[0].Name).Title
	}
	return name
}

func groupTVShows(items []series) [][]series {
	prepared := prepareTVItems(items)
	counts := tvPrefixCounts(prepared)
	byKey := map[string][]series{}
	var order []string
	for _, item := range prepared {
		key := tvAssignKey(item, counts)
		if _, ok := byKey[key]; !ok {
			order = append(order, key)
		}
		byKey[key] = append(byKey[key], item.item)
	}
	groups := make([][]series, 0, len(order))
	for _, key := range order {
		groups = append(groups, byKey[key])
	}
	return groups
}

func groupedTVSeries(members []series) (series, []series) {
	sort.SliceStable(members, func(i, j int) bool {
		left, right := parseTVCard(members[i].Name), parseTVCard(members[j].Name)
		if left.Season != right.Season {
			return left.Season < right.Season
		}
		if left.Episode != right.Episode {
			return left.Episode < right.Episode
		}
		if members[i].Year != members[j].Year {
			return members[i].Year < members[j].Year
		}
		return members[i].ID < members[j].ID
	})
	rep := members[0]
	name := tvGroupedName(members)
	year := groupedTVYear(members)
	grouped := groupedSeries(rep, name, year, 0)
	grouped.ID = clusterID(members)
	grouped.FID = grouped.ID
	grouped.TV = true
	return grouped, members
}

func groupedTVYear(members []series) string {
	best := 0
	year := ""
	for _, item := range members {
		n := atoiDefault(strings.TrimSpace(item.Year))
		if n <= 0 {
			continue
		}
		if best == 0 || n < best {
			best = n
			year = item.Year
		}
	}
	if year != "" {
		return year
	}
	if len(members) == 0 {
		return ""
	}
	return members[0].Year
}

func tvSeriesDetails(info series, parts []series) seriesDetails {
	if len(parts) == 0 {
		parts = []series{info}
	}
	years := map[string]bool{}
	for _, part := range parts {
		if strings.TrimSpace(part.Year) != "" {
			years[part.Year] = true
		}
	}
	details := seriesDetails{Info: info}
	used := map[int]map[int]bool{}
	for i, part := range parts {
		card := parseTVCard(part.Name)
		season := card.Season
		if season == 0 && len(years) > 1 {
			season = atoiDefault(part.Year)
		}
		if season == 0 {
			season = 1
		}
		epNum := card.Episode
		if epNum == 0 {
			epNum = i + 1
		}
		if used[season] == nil {
			used[season] = map[int]bool{}
		}
		for used[season][epNum] {
			epNum++
		}
		used[season][epNum] = true
		details.Episodes = append(details.Episodes, episode{
			ID:          part.FID,
			SeriesID:    info.ID,
			Season:      season,
			EpisodeNum:  epNum,
			Title:       part.Name,
			FID:         part.FID,
			Duration:    part.Duration,
			DurationSec: part.DurationSec,
			Plot:        part.Plot,
			Icon:        firstNonEmpty(part.Cover, info.Cover),
		})
	}
	sortSeriesEpisodes(details.Episodes)
	return details
}
