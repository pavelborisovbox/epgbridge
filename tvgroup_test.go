package main

import (
	"strings"
	"testing"
)

func TestParseTVCard(t *testing.T) {
	card := parseTVCard("Кстати (сезон 1, выпуск 100)")
	if card.Title != "Кстати" || card.Season != 1 || card.Episode != 100 {
		t.Fatalf("kstat = %#v", card)
	}
	card = parseTVCard("Comedy Club выпуск 476")
	if card.Title != "Comedy Club" || card.Episode != 476 {
		t.Fatalf("comedy = %#v", card)
	}
	card = parseTVCard("Звёзды. Выпуск 3")
	if card.Title != "Звёзды" || card.Episode != 3 {
		t.Fatalf("stars = %#v", card)
	}
	card = parseTVCard("Танцы со звездами 11 сезон 01 выпуск")
	if card.Title != "Танцы со звездами" || card.Season != 11 || card.Episode != 1 {
		t.Fatalf("dance = %#v", card)
	}
	card = parseTVCard("Новогодний Голубой Огонек 2022")
	if card.Title != "Новогодний Голубой Огонек" {
		t.Fatalf("ogonek = %#v", card)
	}
	card = parseTVCard("Новогодний «Голубой огонёк» 1983")
	if card.Title != "Новогодний Голубой огонёк" {
		t.Fatalf("quoted ogonek = %#v", card)
	}
	card = parseTVCard("Танцы Со Звездами - Сезон 2010 - 1-ый Выпуск")
	if card.Title != "Танцы Со Звездами" || card.Season != 2010 || card.Episode != 1 {
		t.Fatalf("dance 2010 = %#v", card)
	}
}

func TestGroupTVShowsMergesEpisodes(t *testing.T) {
	grouped := groupSeries([]series{
		{ID: "111313", FID: "111313", Name: "Звёзды. Выпуск 1", Year: "2024", CategoryID: "6", TV: true},
		{ID: "111344", FID: "111344", Name: "Звёзды. Выпуск 2", Year: "2024", CategoryID: "6", TV: true},
		{ID: "111350", FID: "111350", Name: "Звёзды. Выпуск 3", Year: "2024", CategoryID: "6", TV: true},
		{ID: "43144", FID: "43144", Name: "Comedy Club выпуск 476", Year: "2018", CategoryID: "6", TV: true},
		{ID: "43239", FID: "43239", Name: "Comedy Club выпуск 477", Year: "2018", CategoryID: "6", TV: true},
		{ID: "43251", FID: "43251", Name: "Comedy Club выпуск 478", Year: "2018", CategoryID: "6", TV: true},
		{ID: "70266", FID: "70266", Name: "Comedy Club на Первом. Выпуск 1.", Year: "2006", CategoryID: "6", TV: true},
		{ID: "70913", FID: "70913", Name: "Comedy Club на Первом. Выпуск 2.", Year: "2006", CategoryID: "6", TV: true},
		{ID: "70206", FID: "70206", Name: "Comedy Club на Первом. Выпуск 3.", Year: "2007", CategoryID: "6", TV: true},
		{ID: "85768", FID: "85768", Name: "Новый Comedy Club", Year: "2017", CategoryID: "6", TV: true},
		{ID: "85767", FID: "85767", Name: "Новый Comedy Club", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37314", FID: "37314", Name: "КВН-2017. Вторая 1/2 финала", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37328", FID: "37328", Name: "КВН-2017. Вторая 1/4 финала", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37473", FID: "37473", Name: "КВН-2017. Высшая лига. 1.4 финала. Игра 1", Year: "2017", CategoryID: "6", TV: true},
		{ID: "35918", FID: "35918", Name: "Аполлон 8. Миссия, которая изменила мир", Year: "2018", CategoryID: "6", TV: true},
		{ID: "37914", FID: "37914", Name: "Ледниковый период. День 3", Year: "2007", CategoryID: "6", TV: true},
		{ID: "37952", FID: "37952", Name: "Ледниковый период. День 10", Year: "2007", CategoryID: "6", TV: true},
		{ID: "38055", FID: "38055", Name: "Ледниковый период. Открытие.", Year: "2007", CategoryID: "6", TV: true},
		{ID: "38059", FID: "38059", Name: "Ледниковый период.День 2", Year: "2007", CategoryID: "6", TV: true},
		{ID: "37731", FID: "37731", Name: "Ледниковый период. Дети.  Выпуск 1", Year: "2019", CategoryID: "6", TV: true},
		{ID: "37739", FID: "37739", Name: "Ледниковый период. Дети.  Выпуск 2", Year: "2019", CategoryID: "6", TV: true},
		{ID: "37740", FID: "37740", Name: "Ледниковый период. Дети.  Выпуск 3", Year: "2019", CategoryID: "6", TV: true},
		{ID: "40419", FID: "40419", Name: "Ледниковый период. Дети Гала-концерт", Year: "2019", CategoryID: "6", TV: true},
		{ID: "40949", FID: "40949", Name: "Искатели", Year: "2015", CategoryID: "6", TV: true},
		{ID: "39777", FID: "39777", Name: "Искатели - Аксай", Year: "2013", CategoryID: "6", TV: true},
		{ID: "73286", FID: "73286", Name: "Искатели. Забытый генералиссимус России", Year: "2013", CategoryID: "6", TV: true},
		{ID: "37483", FID: "37483", Name: "КВН-2017. Высшая лига. Вторая 1/2 финала", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37296", FID: "37296", Name: "КВН-2017. Высшая лига. Вторая 1/2 финала", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37480", FID: "37480", Name: "КВН-2017. Детская Лига. Финал", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37479", FID: "37479", Name: "КВН-2017. Детская Лига. Финал. Часть 2", Year: "2017", CategoryID: "6", TV: true},
		{ID: "38052", FID: "38052", Name: "Звёзды на льду. Выпуск 17 - заключительный гала-концерт", Year: "2006", CategoryID: "6", TV: true},
		{ID: "39885", FID: "39885", Name: "Звезды на льду в Канаде 2012", Year: "2012", CategoryID: "6", TV: true},
		{ID: "39911", FID: "39911", Name: "Танцы со звездами 11 сезон 01 выпуск", Year: "2020", CategoryID: "6", TV: true},
		{ID: "39912", FID: "39912", Name: "Танцы со звездами 11 сезон 02 выпуск", Year: "2020", CategoryID: "6", TV: true},
		{ID: "40567", FID: "40567", Name: "Танцы Со Звездами - Сезон 2010 - 1-ый Выпуск", Year: "2010", CategoryID: "6", TV: true},
		{ID: "40817", FID: "40817", Name: "Золотой Глобус. Азорские острова", Year: "2010", CategoryID: "6", TV: true},
		{ID: "40860", FID: "40860", Name: "Золотой Глобус: Бавария", Year: "2010", CategoryID: "6", TV: true},
		{ID: "40823", FID: "40823", Name: "Золотой глобус: Гавайи", Year: "2009", CategoryID: "6", TV: true},
		{ID: "83752", FID: "83752", Name: "Новогодний Голубой Огонек 2022", Year: "2022", CategoryID: "6", TV: true},
		{ID: "83753", FID: "83753", Name: "Новогодний «Голубой огонёк» 1983", Year: "1983", CategoryID: "6", TV: true},
		{ID: "83754", FID: "83754", Name: "Новогодний \"Голубой огонек\" 1985", Year: "1985", CategoryID: "6", TV: true},
		{ID: "37313", FID: "37313", Name: "КВН-2017. Премьер лига. 1 Полуфинал", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37324", FID: "37324", Name: "КВН-2017. Премьер лига. 2 Полуфинал", Year: "2017", CategoryID: "6", TV: true},
		{ID: "37323", FID: "37323", Name: "КВН-2017. Премьер-лига. Вторая 1/2 финала", Year: "2017", CategoryID: "6", TV: true},
		{ID: "39001", FID: "39001", Name: "Уральские пельмени. Холодецкая удаль", Year: "2018", CategoryID: "6", TV: true},
		{ID: "39002", FID: "39002", Name: "Уральские пельмени. Цементо море", Year: "2018", CategoryID: "6", TV: true},
		{ID: "37633", FID: "37633", Name: "КВН Сибирь 2016 / 1-й полуфинал", Year: "2016", CategoryID: "6", TV: true},
		{ID: "37533", FID: "37533", Name: "КВН Сибирь 2016 / Финал", Year: "2016", CategoryID: "6", TV: true},
	})
	byName := map[string]series{}
	for _, item := range grouped.Series {
		byName[item.Name] = item
	}
	if byName["Звёзды"].ID != "111313" || len(grouped.Parts[byName["Звёзды"].ID]) != 3 {
		t.Fatalf("stars = %#v parts=%#v", byName["Звёзды"], grouped.Parts)
	}
	if len(grouped.Parts[byName["Comedy Club"].ID]) != 3 {
		t.Fatalf("comedy = %#v names=%v", grouped.Parts[byName["Comedy Club"].ID], mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Comedy Club на Первом"].ID]) != 3 {
		t.Fatalf("comedy first = %#v names=%v", grouped.Parts[byName["Comedy Club на Первом"].ID], mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Новый Comedy Club"].ID]) != 2 {
		t.Fatalf("new comedy = %#v", grouped.Parts)
	}
	if byName["КВН-2017"].ID == "" && byName["КВН-2017. Высшая лига"].ID == "" {
		t.Fatalf("kvn missing names=%v", mapsKeys(byName))
	}
	kvnCount := 0
	for name, item := range byName {
		if strings.HasPrefix(name, "КВН-2017") {
			kvnCount += len(grouped.Parts[item.ID])
			if strings.Contains(name, "Вторая 1/2") || strings.HasSuffix(name, "Финал") {
				t.Fatalf("kvn leftover stayed separate: %s", name)
			}
		}
	}
	if kvnCount != 10 {
		t.Fatalf("kvn episodes=%d names=%v", kvnCount, mapsKeys(byName))
	}
	premier := byName["КВН-2017. Премьер лига"]
	if premier.ID == "" {
		premier = byName["КВН-2017. Премьер-лига"]
	}
	if premier.ID == "" || len(grouped.Parts[premier.ID]) != 3 {
		t.Fatalf("premier = %#v names=%v", premier, mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Ледниковый период"].ID]) != 4 {
		t.Fatalf("ice = %#v names=%v", grouped.Parts[byName["Ледниковый период"].ID], mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Ледниковый период. Дети"].ID]) != 4 {
		t.Fatalf("ice kids = %#v names=%v", grouped.Parts[byName["Ледниковый период. Дети"].ID], mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Искатели"].ID]) != 3 {
		t.Fatalf("iskateli = %#v names=%v", grouped.Parts[byName["Искатели"].ID], mapsKeys(byName))
	}
	if _, ok := byName["Аполлон 8. Миссия, которая изменила мир"]; !ok {
		t.Fatalf("single documentary was grouped: %#v", mapsKeys(byName))
	}
	if _, ok := byName["Звёзды на льду. Выпуск 17 - заключительный гала-концерт"]; !ok {
		t.Fatalf("ice stars absorbed: %#v", mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Танцы со звездами"].ID])+len(grouped.Parts[byName["Танцы Со Звездами"].ID]) != 3 {
		t.Fatalf("dance = %#v names=%v", mapsKeys(byName), byName["Танцы"])
	}
	gold := byName["Золотой Глобус"]
	if gold.ID == "" {
		gold = byName["Золотой глобус"]
	}
	if len(grouped.Parts[gold.ID]) != 3 {
		t.Fatalf("gold globe = %#v names=%v", gold, mapsKeys(byName))
	}
	ogonek := byName["Новогодний Голубой Огонек"]
	if ogonek.ID == "" {
		ogonek = byName["Новогодний Голубой огонёк"]
	}
	if ogonek.ID == "" {
		ogonek = byName["Новогодний Голубой огонек"]
	}
	if len(grouped.Parts[ogonek.ID]) != 3 {
		t.Fatalf("ogonek = %#v names=%v", ogonek, mapsKeys(byName))
	}
	if len(grouped.Parts[byName["Уральские пельмени"].ID]) != 2 {
		t.Fatalf("pelmeni = %#v names=%v", grouped.Parts[byName["Уральские пельмени"].ID], mapsKeys(byName))
	}
	if len(grouped.Parts[byName["КВН Сибирь 2016"].ID]) != 2 {
		t.Fatalf("kvn siberia = %#v names=%v", grouped.Parts[byName["КВН Сибирь 2016"].ID], mapsKeys(byName))
	}
}

func TestTVSeriesDetailsUsesStreamEpisodes(t *testing.T) {
	info := series{ID: "111313", FID: "111313", Name: "Звёзды", TV: true, Cover: "http://img/show.jpg"}
	details := tvSeriesDetails(info, []series{
		{ID: "111344", FID: "111344", Name: "Звёзды. Выпуск 2", Cover: "http://img/2.jpg", TV: true},
		{ID: "111313", FID: "111313", Name: "Звёзды. Выпуск 1", Cover: "http://img/1.jpg", TV: true},
	})
	if len(details.Episodes) != 2 {
		t.Fatalf("episodes = %#v", details.Episodes)
	}
	if details.Episodes[0].FID != "111313" || details.Episodes[0].EpisodeNum != 1 {
		t.Fatalf("first = %#v", details.Episodes[0])
	}
	if details.Episodes[1].FID != "111344" || details.Episodes[1].EpisodeNum != 2 {
		t.Fatalf("second = %#v", details.Episodes[1])
	}
}

func TestTVSinglesBecomeMovies(t *testing.T) {
	cat := newCatalog()
	cat.SeriesCategories = []category{{ID: "6", Name: "Телепередачи"}}
	cat.Series = []series{
		{ID: "35918", FID: "35918", Name: "Аполлон 8. Миссия, которая изменила мир", Year: "2018", CategoryID: "6", Cover: "http://img/apollo.jpg", TV: true, Duration: "90", DurationSec: 5400},
		{ID: "43144", FID: "43144", Name: "Comedy Club выпуск 476", Year: "2018", CategoryID: "6", TV: true},
		{ID: "43239", FID: "43239", Name: "Comedy Club выпуск 477", Year: "2018", CategoryID: "6", TV: true},
	}
	cat.index()
	if len(cat.TVMovies) != 1 || cat.TVMovies[0].Name != "Аполлон 8. Миссия, которая изменила мир" {
		t.Fatalf("tv movies = %#v", cat.TVMovies)
	}
	if _, ok := cat.MovieByID["35918"]; !ok {
		t.Fatal("single documentary missing from movies")
	}
	if len(cat.vodMovies()) != 1 {
		t.Fatalf("vod movies = %#v", cat.vodMovies())
	}
	foundCat := false
	for _, item := range cat.vodCategories() {
		if item.ID == "6" && item.Name == "Телепередачи" {
			foundCat = true
		}
	}
	if !foundCat {
		t.Fatalf("vod categories = %#v", cat.vodCategories())
	}
	if len(cat.Grouped) != 1 || cat.Grouped[0].Name != "Comedy Club" {
		t.Fatalf("series = %#v", cat.Grouped)
	}
	if _, ok := cat.SeriesByID["35918"]; ok {
		t.Fatal("single documentary stayed in series")
	}
}

func mapsKeys(items map[string]series) []string {
	out := make([]string, 0, len(items))
	for key := range items {
		out = append(out, key)
	}
	return out
}
