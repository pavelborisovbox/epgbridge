package main

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxSeriesSeason    = 60
	homonymYearGap     = 5
	plotSimilarJaccard = 0.35
)

var (
	seriesQualityTailRE = regexp.MustCompile(`(?i)(?:\s*[\[(]?(?:HDR10\+?|HDR|UHD|4K|FHD|HD)[\])]?)+$`)
	seriesYearTailRE    = regexp.MustCompile(`\s*\((?:19|20)\d{2}\)\s*$`)
	seriesNoteTailRE    = regexp.MustCompile(`(?i)(?:[\s.:,-]+(?:конец|без цензуры|версия\s*18\+|рождественский выпуск))+$`)
	seriesEpisodeTailRE = regexp.MustCompile(`(?i)(?:[\s.:,-]+)?(?:серии|серия|эпизоды|эпизод)\s*:?\s*(\d{1,3})(?:\s*[-–—]\s*(\d{1,3}))?(?:\s*из\s*\d{1,3})?\s*\.?$`)
	seriesSeasonTailRE  = regexp.MustCompile(`(?i)(?:[\s.:,-]+)?(?:сезон|season)\s*(\d{1,4})(?:\s*[-–—,]\s*(\d{1,2}))?\s*\.?$`)
	seriesWordRE        = regexp.MustCompile(`(?i)[a-zа-яё0-9]{4,}`)
)

type seriesCard struct {
	Title        string
	SeasonStart  int
	SeasonEnd    int
	EpisodeStart int
	EpisodeEnd   int
	Partial      bool
	Pack         bool
}

func parseSeriesCard(name string) seriesCard {
	raw := strings.TrimSpace(name)
	text := raw
	for {
		next := strings.TrimSpace(seriesQualityTailRE.ReplaceAllString(text, ""))
		next = strings.TrimSpace(seriesYearTailRE.ReplaceAllString(next, ""))
		next = strings.TrimSpace(seriesNoteTailRE.ReplaceAllString(next, ""))
		if next == text {
			break
		}
		text = next
	}
	card := seriesCard{Title: strings.TrimSpace(strings.Trim(text, ".-–—,: "))}
	if m := seriesEpisodeTailRE.FindStringSubmatch(text); len(m) == 3 {
		card.EpisodeStart, _ = strconv.Atoi(m[1])
		card.EpisodeEnd = card.EpisodeStart
		if m[2] != "" {
			card.EpisodeEnd, _ = strconv.Atoi(m[2])
		}
		card.Partial = card.EpisodeStart > 0
		text = strings.TrimSpace(text[:len(text)-len(m[0])])
	}
	if m := seriesSeasonTailRE.FindStringSubmatch(text); len(m) == 3 {
		start, _ := strconv.Atoi(m[1])
		end := start
		if m[2] != "" {
			end, _ = strconv.Atoi(m[2])
		}
		if start > 0 && start <= maxSeriesSeason && end >= start && end <= maxSeriesSeason {
			card.SeasonStart = start
			card.SeasonEnd = end
			card.Pack = end > start
			text = strings.TrimSpace(text[:len(text)-len(m[0])])
		}
	}
	title := strings.TrimSpace(strings.Trim(text, ".-–—,: "))
	if title == "" {
		title = raw
		card.SeasonStart, card.SeasonEnd, card.Pack = 0, 0, false
	}
	card.Title = title
	return card
}

func normalizeSeriesTitle(title string) string {
	title = strings.ToLower(strings.TrimSpace(title))
	title = strings.ReplaceAll(title, "ё", "е")
	var b strings.Builder
	prevSpace := false
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			prevSpace = false
			continue
		}
		if !prevSpace {
			b.WriteByte(' ')
			prevSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func plotTokens(plot string) map[string]struct{} {
	plot = strings.ToLower(strings.ReplaceAll(plot, "ё", "е"))
	out := map[string]struct{}{}
	for _, word := range seriesWordRE.FindAllString(plot, -1) {
		out[word] = struct{}{}
	}
	return out
}

func plotJaccard(a, b string) (float64, bool) {
	left, right := plotTokens(a), plotTokens(b)
	if len(left) == 0 || len(right) == 0 {
		return 0, false
	}
	inter := 0
	for word := range left {
		if _, ok := right[word]; ok {
			inter++
		}
	}
	union := len(left) + len(right) - inter
	if union == 0 {
		return 0, false
	}
	return float64(inter) / float64(union), true
}

func plotsSimilar(a, b string) bool {
	score, ok := plotJaccard(a, b)
	return ok && score >= plotSimilarJaccard
}

func seriesYear(item series) int {
	return atoiDefault(strings.TrimSpace(item.Year))
}

func seriesHasQualityTag(name string) bool {
	return seriesQualityTailRE.MatchString(strings.TrimSpace(name))
}

type groupedCatalog struct {
	Series     []series
	ByID       map[string]series
	GroupOf    map[string]string
	Parts      map[string][]series
	Categories map[string]map[string]bool
}

func groupSeries(items []series) groupedCatalog {
	out := groupedCatalog{
		ByID:       map[string]series{},
		GroupOf:    map[string]string{},
		Parts:      map[string][]series{},
		Categories: map[string]map[string]bool{},
	}
	byTitle := map[string][]series{}
	var singles []series
	var tvItems []series
	for _, item := range items {
		if item.TV {
			tvItems = append(tvItems, item)
			continue
		}
		card := parseSeriesCard(item.Name)
		key := normalizeSeriesTitle(card.Title)
		if card.SeasonStart == 0 || key == "" {
			singles = append(singles, item)
			continue
		}
		byTitle[key] = append(byTitle[key], item)
	}
	for _, item := range singles {
		out.addGroup(groupedSeries(item, item.Name, item.Year, 0), []series{item}, []series{item})
	}
	for _, members := range byTitle {
		for _, cluster := range splitSeriesClusters(members) {
			sources := chooseSeriesSources(cluster)
			if len(sources) == 0 {
				sources = cluster
			}
			rep := representativeSeries(sources)
			card := parseSeriesCard(rep.Name)
			name := card.Title
			year := groupedSeriesYear(sources)
			lookup := groupedLookupSeason(sources)
			grouped := groupedSeries(rep, name, year, lookup)
			grouped.ID = clusterID(cluster)
			grouped.FID = grouped.ID
			out.addGroup(grouped, sources, cluster)
		}
	}
	for _, members := range groupTVShows(tvItems) {
		grouped, sources := groupedTVSeries(append([]series(nil), members...))
		out.addGroup(grouped, sources, members)
	}
	sort.Slice(out.Series, func(i, j int) bool {
		if out.Series[i].Name == out.Series[j].Name {
			return out.Series[i].ID < out.Series[j].ID
		}
		return out.Series[i].Name < out.Series[j].Name
	})
	disambiguateHomonyms(out.Series)
	for i, item := range out.Series {
		out.ByID[item.ID] = item
		out.Series[i] = item
	}
	return out
}

func (g *groupedCatalog) addGroup(item series, sources, members []series) {
	item.Added = latestSeriesAdded(members)
	g.Series = append(g.Series, item)
	g.ByID[item.ID] = item
	g.Parts[item.ID] = append([]series(nil), sources...)
	cats := map[string]bool{}
	for _, member := range members {
		g.GroupOf[member.ID] = item.ID
		if member.CategoryID != "" {
			cats[member.CategoryID] = true
		}
	}
	g.Categories[item.ID] = cats
}

func groupedSeries(rep series, name, year string, lookup int) series {
	rep.Name = name
	if year != "" {
		rep.Year = year
	}
	rep.LookupSeason = lookup
	return rep
}

func clusterID(members []series) string {
	best := members[0].ID
	bestN := atoiDefault(best)
	for _, item := range members[1:] {
		n := atoiDefault(item.ID)
		if bestN == 0 || (n > 0 && n < bestN) || (bestN == 0 && item.ID < best) {
			best = item.ID
			bestN = n
		}
	}
	return best
}

func representativeSeries(sources []series) series {
	best := sources[0]
	bestSeason := parseSeriesCard(best.Name).SeasonStart
	for _, item := range sources[1:] {
		season := parseSeriesCard(item.Name).SeasonStart
		if bestSeason == 0 || (season > 0 && season < bestSeason) {
			best = item
			bestSeason = season
		}
	}
	return best
}

func groupedSeriesYear(sources []series) string {
	bestSeason := 0
	year := ""
	for _, item := range sources {
		season := parseSeriesCard(item.Name).SeasonStart
		if season <= 0 {
			continue
		}
		if bestSeason == 0 || season < bestSeason {
			bestSeason = season
			year = item.Year
		}
	}
	if year != "" {
		return year
	}
	if len(sources) == 0 {
		return ""
	}
	return sources[0].Year
}

func groupedLookupSeason(sources []series) int {
	season := 0
	for _, item := range sources {
		card := parseSeriesCard(item.Name)
		if card.Pack || card.SeasonStart <= 0 {
			return 0
		}
		if season == 0 {
			season = card.SeasonStart
			continue
		}
		if card.SeasonStart != season {
			return 0
		}
	}
	return season
}

func splitSeriesClusters(members []series) [][]series {
	if len(members) <= 1 {
		return [][]series{members}
	}
	conflicts := conflictingSeasonGroups(members)
	if len(conflicts) == 0 {
		return [][]series{members}
	}
	if !hasStableSeasonChain(members, conflicts) {
		return clustersFromSeeds(members, conflictSeeds(conflicts))
	}
	main, extras := splitOutliers(members, conflicts)
	clusters := [][]series{main}
	if len(extras) > 0 && !seasonsCovered(main, extras) {
		clusters = append(clusters, splitSeriesClusters(extras)...)
	}
	return clusters
}

func seasonsCovered(main, extras []series) bool {
	have := map[int]bool{}
	for _, item := range main {
		card := parseSeriesCard(item.Name)
		if card.SeasonStart > 0 {
			have[card.SeasonStart] = true
		}
	}
	for _, item := range extras {
		card := parseSeriesCard(item.Name)
		if card.SeasonStart <= 0 || !have[card.SeasonStart] {
			return false
		}
	}
	return true
}

func conflictingSeasonGroups(members []series) map[int][][]series {
	bySeason := map[int][]series{}
	for _, item := range members {
		card := parseSeriesCard(item.Name)
		if card.SeasonStart <= 0 || card.Pack {
			continue
		}
		bySeason[card.SeasonStart] = append(bySeason[card.SeasonStart], item)
	}
	out := map[int][][]series{}
	for season, items := range bySeason {
		if len(items) < 2 {
			continue
		}
		groups := clusterByPlot(items)
		if len(groups) < 2 {
			continue
		}
		minYear, maxYear := 0, 0
		for _, group := range groups {
			year := seriesYear(group[0])
			if year == 0 {
				continue
			}
			if minYear == 0 || year < minYear {
				minYear = year
			}
			if year > maxYear {
				maxYear = year
			}
		}
		if minYear > 0 && maxYear-minYear >= homonymYearGap {
			out[season] = groups
		}
	}
	return out
}

func hasStableSeasonChain(members []series, conflicts map[int][][]series) bool {
	seasons := map[int]bool{}
	for _, item := range members {
		card := parseSeriesCard(item.Name)
		if card.SeasonStart <= 0 || card.Pack || conflicts[card.SeasonStart] != nil {
			continue
		}
		seasons[card.SeasonStart] = true
	}
	return len(seasons) > 0
}

func splitOutliers(members []series, conflicts map[int][][]series) ([]series, []series) {
	chainYears := map[int]int{}
	for _, item := range members {
		card := parseSeriesCard(item.Name)
		if card.SeasonStart <= 0 || card.Pack || conflicts[card.SeasonStart] != nil {
			continue
		}
		year := seriesYear(item)
		if year == 0 {
			continue
		}
		if prev, ok := chainYears[card.SeasonStart]; !ok || year < prev {
			chainYears[card.SeasonStart] = year
		}
	}
	keep := map[string]bool{}
	for season, groups := range conflicts {
		best := 0
		bestGap := 1 << 30
		for i, group := range groups {
			gap := yearGapToChain(seriesYear(group[0]), chainYears, season)
			if gap < bestGap {
				best = i
				bestGap = gap
			}
		}
		for _, member := range groups[best] {
			keep[member.ID] = true
		}
	}
	var main, extras []series
	for _, item := range members {
		card := parseSeriesCard(item.Name)
		if card.Pack || conflicts[card.SeasonStart] == nil || keep[item.ID] {
			main = append(main, item)
			continue
		}
		extras = append(extras, item)
	}
	return main, extras
}

func yearGapToChain(year int, chainYears map[int]int, season int) int {
	if year == 0 || len(chainYears) == 0 {
		return 1 << 20
	}
	best := 1 << 20
	for otherSeason, otherYear := range chainYears {
		expected := otherYear + (season - otherSeason)
		gap := absInt(year - expected)
		if gap < best {
			best = gap
		}
	}
	return best
}

func conflictSeeds(conflicts map[int][][]series) []series {
	var seeds []series
	for _, groups := range conflicts {
		for _, group := range groups {
			seeds = append(seeds, group[0])
		}
	}
	return seeds
}

func clustersFromSeeds(members []series, seeds []series) [][]series {
	clusters := make([][]series, 0, len(seeds))
	for _, seed := range seeds {
		placed := false
		for i, cluster := range clusters {
			if plotsSimilar(seed.Plot, cluster[0].Plot) || absInt(seriesYear(seed)-seriesYear(cluster[0])) < homonymYearGap {
				clusters[i] = append(clusters[i], seed)
				placed = true
				break
			}
		}
		if !placed {
			clusters = append(clusters, []series{seed})
		}
	}
	if len(clusters) < 2 {
		return [][]series{members}
	}
	assigned := map[string]bool{}
	for _, cluster := range clusters {
		for _, item := range cluster {
			assigned[item.ID] = true
		}
	}
	for _, item := range members {
		if assigned[item.ID] {
			continue
		}
		idx := bestCluster(item, clusters)
		clusters[idx] = append(clusters[idx], item)
	}
	return clusters
}

func clusterByPlot(items []series) [][]series {
	var groups [][]series
	for _, item := range items {
		placed := false
		for i, group := range groups {
			if plotsSimilar(item.Plot, group[0].Plot) || absInt(seriesYear(item)-seriesYear(group[0])) < homonymYearGap {
				groups[i] = append(groups[i], item)
				placed = true
				break
			}
		}
		if !placed {
			groups = append(groups, []series{item})
		}
	}
	return groups
}

func bestCluster(item series, clusters [][]series) int {
	best := 0
	bestScore := -1.0
	bestYearGap := 1 << 30
	for i, cluster := range clusters {
		score := 0.0
		yearGap := 1 << 30
		for _, member := range cluster {
			if value, ok := plotJaccard(item.Plot, member.Plot); ok && value > score {
				score = value
			}
			if gap := absInt(seriesYear(item) - seriesYear(member)); seriesYear(item) > 0 && seriesYear(member) > 0 && gap < yearGap {
				yearGap = gap
			}
		}
		if score > bestScore || (score == bestScore && yearGap < bestYearGap) {
			best = i
			bestScore = score
			bestYearGap = yearGap
		}
	}
	return best
}

func chooseSeriesSources(cluster []series) []series {
	fullBySeason := map[int][]series{}
	partialBySeason := map[int][]series{}
	var packs []series
	for _, item := range cluster {
		card := parseSeriesCard(item.Name)
		switch {
		case card.Pack:
			packs = append(packs, item)
		case card.Partial && card.SeasonStart > 0:
			partialBySeason[card.SeasonStart] = append(partialBySeason[card.SeasonStart], item)
		case card.SeasonStart > 0:
			fullBySeason[card.SeasonStart] = append(fullBySeason[card.SeasonStart], item)
		}
	}
	covered := map[int]bool{}
	var sources []series
	for season, items := range fullBySeason {
		sources = append(sources, pickSeriesSource(items))
		covered[season] = true
	}
	for season, items := range partialBySeason {
		if covered[season] {
			continue
		}
		sources = append(sources, items...)
		covered[season] = true
	}
	for _, pack := range packs {
		card := parseSeriesCard(pack.Name)
		missing := false
		for season := card.SeasonStart; season <= card.SeasonEnd; season++ {
			if !covered[season] {
				missing = true
				break
			}
		}
		if missing || len(covered) == 0 {
			sources = append(sources, pack)
			for season := card.SeasonStart; season <= card.SeasonEnd; season++ {
				covered[season] = true
			}
		}
	}
	sort.Slice(sources, func(i, j int) bool {
		left, right := parseSeriesCard(sources[i].Name), parseSeriesCard(sources[j].Name)
		if left.SeasonStart == right.SeasonStart {
			return sources[i].ID < sources[j].ID
		}
		return left.SeasonStart < right.SeasonStart
	})
	return sources
}

func pickSeriesSource(items []series) series {
	best := items[0]
	for _, item := range items[1:] {
		if betterSeriesSource(item, best) {
			best = item
		}
	}
	return best
}

func betterSeriesSource(candidate, current series) bool {
	candQuality := seriesHasQualityTag(candidate.Name)
	currQuality := seriesHasQualityTag(current.Name)
	if candQuality != currQuality {
		return !candQuality
	}
	candID, currID := atoiDefault(candidate.ID), atoiDefault(current.ID)
	if candID != currID {
		return candID > currID
	}
	return candidate.ID > current.ID
}

func disambiguateHomonyms(items []series) {
	counts := map[string]int{}
	for _, item := range items {
		counts[normalizeSeriesTitle(item.Name)]++
	}
	for i, item := range items {
		if counts[normalizeSeriesTitle(item.Name)] < 2 {
			continue
		}
		if item.Year != "" {
			items[i].Name = item.Name + " (" + item.Year + ")"
		}
	}
}

func remapSeriesEpisodes(details seriesDetails, source series, groupID string) seriesDetails {
	card := parseSeriesCard(source.Name)
	out := details
	out.Episodes = append([]episode(nil), details.Episodes...)
	seasons := map[int]bool{}
	for _, ep := range out.Episodes {
		seasons[ep.Season] = true
	}
	rewrite := card.SeasonStart > 0 && !card.Pack && len(seasons) == 1
	if rewrite {
		for season := range seasons {
			if season == card.SeasonStart {
				rewrite = false
			}
		}
	}
	for i := range out.Episodes {
		out.Episodes[i].SeriesID = groupID
		if rewrite {
			out.Episodes[i].Season = card.SeasonStart
		}
	}
	return out
}

func seriesArtworkSeasonHint(details seriesDetails) int {
	if season := parseSeriesSeason(details.Info.Name); season > 0 {
		return season
	}
	return details.Info.LookupSeason
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
