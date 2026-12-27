package main

import (
	"net/http"
	"strconv"
	"strings"
)

const (
	xtreamRoleNone  = ""
	xtreamRoleAdult = "adult"
	xtreamRoleKids  = "kids"

	kidsCatCartoons      = "kids_cartoons"
	kidsCatFamilyMovies  = "kids_family_movies"
	kidsCatDocuMovies    = "kids_documovies"
	kidsCatCartoonSeries = "kids_cartoon_series"
	kidsCatFamilySeries  = "kids_family_series"
	kidsCatDocuSeries    = "kids_docuseries"
)

var kidsAllowGenres = []string{
	"мультфильм",
	"детский",
	"семейный",
	"документальный",
	"animation",
	"family",
	"kids",
	"documentary",
}

var kidsBlockGenres = []string{
	"ужасы",
	"триллер",
	"криминал",
	"эротика",
	"военный",
	"аниме",
	"для взрослых",
	"18+",
	"horror",
	"thriller",
	"crime",
	"adult",
	"anime",
}

func normalizeKidsMaxAge(age int) int {
	switch {
	case age <= 0:
		return 0
	case age <= 6:
		return 6
	case age <= 12:
		return 12
	default:
		return 16
	}
}

func cleanStringList(in []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func normalizeIMDbID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0" {
		return ""
	}
	if strings.HasPrefix(raw, "tt") {
		return raw
	}
	if _, err := strconv.Atoi(raw); err == nil {
		for len(raw) < 7 {
			raw = "0" + raw
		}
		return "tt" + raw
	}
	return ""
}

// isKidsCandidate checks whether a title's genres qualify it for the kids
// catalog pre-filter (must have at least one kids/family genre and no blocked
// adult genres).
func isKidsCandidate(genre string) bool {
	low := strings.ToLower(strings.TrimSpace(genre))
	if low == "" {
		return false
	}
	for _, blocked := range kidsBlockGenres {
		if strings.Contains(low, blocked) {
			return false
		}
	}
	for _, allowed := range kidsAllowGenres {
		if strings.Contains(low, allowed) {
			return true
		}
	}
	return false
}

func isCartoonGenre(genre string) bool {
	low := strings.ToLower(genre)
	return strings.Contains(low, "мультфильм") || strings.Contains(low, "animation")
}

func isDocuGenre(genre, categoryID string) bool {
	if categoryID == kinoID("category", "documovie") || categoryID == kinoID("category", "docuserial") {
		return true
	}
	low := strings.ToLower(genre)
	return strings.Contains(low, "документальн") || strings.Contains(low, "documentary")
}

func isKidsItemCandidate(genre, categoryID string) bool {
	if isKidsCandidate(genre) {
		return true
	}
	if categoryID == kinoID("category", "documovie") || categoryID == kinoID("category", "docuserial") {
		low := strings.ToLower(genre)
		for _, blocked := range kidsBlockGenres {
			if strings.Contains(low, blocked) {
				return false
			}
		}
		return true
	}
	return false
}

func (a *app) xtreamAuthRole(user, pass string) string {
	cfg := a.currentConfig()
	if user == "" || pass == "" {
		return xtreamRoleNone
	}
	if user == cfg.XtreamUsername && pass == cfg.XtreamPassword {
		return xtreamRoleAdult
	}
	if cfg.KidsEnabled {
		kidsUser := firstNonEmpty(cfg.KidsUsername, "kids")
		kidsPass := firstNonEmpty(cfg.KidsPassword, cfg.XtreamPassword)
		if user == kidsUser && pass == kidsPass {
			return xtreamRoleKids
		}
	}
	return xtreamRoleNone
}

func (a *app) kidsGroupAllowed(g Group, displayName string) bool {
	cfg := a.currentConfig()
	if len(cfg.KidsTVGroups) == 0 {
		return strings.Contains(strings.ToLower(displayName), "дет")
	}
	for _, want := range cfg.KidsTVGroups {
		if want == g.ID || strings.EqualFold(want, displayName) || strings.EqualFold(want, g.SourceName) {
			return true
		}
	}
	return false
}

func (a *app) kidsChannelCount() int {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.lib == nil {
		return 0
	}
	n := 0
	for _, group := range a.lib.sortedGroups() {
		if group.Hidden {
			continue
		}
		name := a.lib.displayGroupName(group)
		if !a.kidsGroupAllowed(group, name) {
			continue
		}
		for _, ch := range a.lib.channelsInGroup(group.ID) {
			if a.lib.channelShown(ch) {
				n++
			}
		}
	}
	return n
}

func (a *app) kidsLiveCategories() []map[string]any {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.lib == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0)
	for _, group := range a.lib.sortedGroups() {
		if group.Hidden {
			continue
		}
		name := a.lib.displayGroupName(group)
		if !a.kidsGroupAllowed(group, name) {
			continue
		}
		visible := false
		for _, ch := range a.lib.channelsInGroup(group.ID) {
			if a.lib.channelShown(ch) {
				visible = true
				break
			}
		}
		if !visible {
			continue
		}
		out = append(out, map[string]any{
			"category_id":   strconv.Itoa(liveID(group.ID)),
			"category_name": name,
			"parent_id":     0,
		})
	}
	return out
}

func (a *app) kidsLiveStreams(r *http.Request, categoryID string) []map[string]any {
	allowedCats := map[string]bool{}
	for _, cat := range a.kidsLiveCategories() {
		allowedCats[cat["category_id"].(string)] = true
	}
	all := a.playlistStreams(r, categoryID)
	out := make([]map[string]any, 0)
	num := 1
	for _, item := range all {
		catID, _ := item["category_id"].(string)
		if !allowedCats[catID] {
			continue
		}
		item["num"] = num
		out = append(out, item)
		num++
	}
	return out
}

func (a *app) kidsCategories(vod bool) []map[string]any {
	if vod {
		return []map[string]any{
			{"category_id": kidsCatCartoons, "category_name": "Мультфильмы", "parent_id": 0},
			{"category_id": kidsCatFamilyMovies, "category_name": "Семейное кино", "parent_id": 0},
			{"category_id": kidsCatDocuMovies, "category_name": "Документальные фильмы", "parent_id": 0},
		}
	}
	return []map[string]any{
		{"category_id": kidsCatCartoonSeries, "category_name": "Мультсериалы", "parent_id": 0},
		{"category_id": kidsCatFamilySeries, "category_name": "Семейные сериалы", "parent_id": 0},
		{"category_id": kidsCatDocuSeries, "category_name": "Документальные сериалы", "parent_id": 0},
	}
}

var kidsForeignRatingChoices = []string{"G", "PG", "PG-13", "R"}

func normalizeKidsForeignRatings(in []string) []string {
	want := map[string]bool{}
	for _, raw := range in {
		rating := strings.ToUpper(strings.TrimSpace(raw))
		if rating == "PG13" {
			rating = "PG-13"
		}
		for _, choice := range kidsForeignRatingChoices {
			if rating == choice {
				want[choice] = true
			}
		}
	}
	out := make([]string, 0, len(kidsForeignRatingChoices))
	for _, choice := range kidsForeignRatingChoices {
		if want[choice] {
			out = append(out, choice)
		}
	}
	return out
}

func defaultKidsForeignRatings(maxAge int) []string {
	maxAge = normalizeKidsMaxAge(maxAge)
	out := []string{"G"}
	if maxAge >= 6 {
		out = append(out, "PG")
	}
	if maxAge >= 12 {
		out = append(out, "PG-13")
	}
	return out
}

func (cfg config) kidsForeignRatings() []string {
	if cfg.KidsForeignRatings == nil {
		return defaultKidsForeignRatings(cfg.KidsMaxAge)
	}
	return normalizeKidsForeignRatings(cfg.KidsForeignRatings)
}

func foreignRatingGroup(entry ageRatingEntry) string {
	switch {
	case entry.Age <= 0:
		return "G"
	case entry.Age <= 6:
		return "PG"
	case entry.Age <= 12:
		return "PG-13"
	default:
		return "R"
	}
}

func (a *app) kidsRatingAllowed(entry ageRatingEntry) bool {
	if entry.Status != ageStatusOK {
		return false
	}
	if ageIsRussian(entry) {
		return entry.Age <= normalizeKidsMaxAge(a.currentConfig().KidsMaxAge)
	}
	group := foreignRatingGroup(entry)
	for _, want := range a.currentConfig().kidsForeignRatings() {
		if want == group {
			return true
		}
	}
	return false
}

func (a *app) kidsAgeAllowed(key string) bool {
	if a.ageRatings == nil {
		return false
	}
	entry, ok := a.ageRatings.get(key)
	if !ok {
		return false
	}
	return a.kidsRatingAllowed(entry)
}

func (a *app) kidsMovieCount() int {
	kino := a.kinoSource().snapshot().vod
	if kino == nil {
		return 0
	}
	categories := a.vodCategoryNames(true)
	n := 0
	seen := make(map[string]bool)
	for _, item := range kino.movies {
		if seen[item.ID] || !isKidsItemCandidate(item.Genre, item.CategoryID) || a.kidsAnimeMovieHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		if a.kidsAgeAllowed("movie:" + item.ID) {
			n++
		}
	}
	return n
}

func (a *app) kidsSeriesCount() int {
	kino := a.kinoSource().snapshot().vod
	if kino == nil {
		return 0
	}
	categories := a.vodCategoryNames(false)
	n := 0
	seen := make(map[string]bool)
	for _, item := range kino.series {
		if seen[item.ID] || !isKidsItemCandidate(item.Genre, item.CategoryID) || a.kidsAnimeSeriesHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		if a.kidsAgeAllowed("series:" + item.ID) {
			n++
		}
	}
	return n
}

func (a *app) kidsMovies(categoryID string) []map[string]any {
	kino := a.kinoSource().snapshot().vod
	if kino == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0)
	seen := make(map[string]bool)
	categories := a.vodCategoryNames(true)
	num := 1
	for _, item := range kino.movies {
		if seen[item.ID] || !isKidsItemCandidate(item.Genre, item.CategoryID) {
			continue
		}
		if a.kidsAnimeMovieHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		if !a.kidsAgeAllowed("movie:" + item.ID) {
			continue
		}
		catID := kidsCatFamilyMovies
		if isCartoonGenre(item.Genre) {
			catID = kidsCatCartoons
		} else if isDocuGenre(item.Genre, item.CategoryID) {
			catID = kidsCatDocuMovies
		}
		if categoryID != "" && categoryID != catID {
			continue
		}
		row := map[string]any{
			"num":                 num,
			"name":                item.Name,
			"stream_type":         "movie",
			"stream_id":           atoiDefault(item.ID),
			"stream_icon":         betterPosterURL(item.Icon),
			"rating":              item.Rating,
			"rating_5based":       0,
			"added":               xtreamAddedDate,
			"category_id":         catID,
			"container_extension": "m3u8",
			"custom_sid":          "",
			"direct_source":       "",
		}
		attachTMDBFields(row, a.tmdbIDFor(false, item.ID))
		out = append(out, row)
		num++
	}
	return out
}

func (a *app) kidsSeries(categoryID string) []map[string]any {
	kino := a.kinoSource().snapshot().vod
	if kino == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0)
	seen := make(map[string]bool)
	categories := a.vodCategoryNames(false)
	num := 1
	for _, item := range kino.series {
		if seen[item.ID] || !isKidsItemCandidate(item.Genre, item.CategoryID) {
			continue
		}
		if a.kidsAnimeSeriesHidden(item, categories) {
			continue
		}
		seen[item.ID] = true
		if !a.kidsAgeAllowed("series:" + item.ID) {
			continue
		}
		catID := kidsCatFamilySeries
		if isCartoonGenre(item.Genre) {
			catID = kidsCatCartoonSeries
		} else if isDocuGenre(item.Genre, item.CategoryID) {
			catID = kidsCatDocuSeries
		}
		if categoryID != "" && categoryID != catID {
			continue
		}
		row := map[string]any{
			"num":              num,
			"name":             item.Name,
			"series_id":        atoiDefault(item.ID),
			"cover":            a.playerImageURL(betterPosterURL(item.Cover)),
			"plot":             item.Plot,
			"cast":             item.Cast,
			"director":         item.Director,
			"genre":            item.Genre,
			"releaseDate":      item.Year,
			"last_modified":    xtreamAddedDate,
			"rating":           item.Rating,
			"rating_5based":    0,
			"backdrop_path":    []string{},
			"youtube_trailer":  item.Trailer,
			"episode_run_time": "",
			"category_id":      catID,
		}
		attachTMDBFields(row, a.tmdbIDFor(true, item.ID))
		out = append(out, row)
		num++
	}
	return out
}
