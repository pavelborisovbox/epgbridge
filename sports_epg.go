package main

import (
	"encoding/xml"
	"strings"
	"unicode"
)

type sportsTeamEntry struct {
	en       string
	national bool
}

// footballTeams maps normalized Russian (and common Cyrillic) team names to
// canonical English names that Lume's SportsMatcher recognizes against ESPN.
var footballTeams = buildFootballTeams()

var footballContextWords = map[string]bool{
	"футбол":        true,
	"футбольный":    true,
	"футбольная":    true,
	"матч":          true,
	"лига":          true,
	"лиги":          true,
	"чемпионат":     true,
	"чемпионата":    true,
	"кубок":         true,
	"кубка":         true,
	"суперкубок":    true,
	"премьер":       true,
	"апл":           true,
	"рпл":           true,
	"бундеслига":    true,
	"бундеслиги":    true,
	"ла":            false, // handled as phrase "ла лига"
	"уефа":          true,
	"фифа":          true,
	"евро":          true,
	"чм":            true,
	"лч":            true,
	"ле":            true,
	"тур":           true,
	"финал":         true,
	"полуфинал":     true,
	"четвертьфинал": true,
	"плей":          true,
	"спорт":         true,
	"football":      true,
	"soccer":        true,
	"uefa":          true,
	"fifa":          true,
	"champions":     true,
	"europa":        true,
	"premier":       true,
	"bundesliga":    true,
	"serie":         true,
	"ligue":         true,
}

func buildFootballTeams() map[string]sportsTeamEntry {
	out := make(map[string]sportsTeamEntry, 400)
	add := func(en string, national bool, aliases ...string) {
		for _, a := range aliases {
			norm := normalizeSportsPhrase(a)
			if norm != "" {
				out[norm] = sportsTeamEntry{en: en, national: national}
			}
		}
	}

	// --- АПЛ (Premier League) ---
	add("Arsenal", false, "Арсенал", "Арсенал Лондон")
	add("Aston Villa", false, "Астон Вилла")
	add("Bournemouth", false, "Борнмут")
	add("Brentford", false, "Брентфорд")
	add("Brighton", false, "Брайтон", "Брайтон энд Хоув Альбион")
	add("Burnley", false, "Бернли", "Бёрнли")
	add("Chelsea", false, "Челси")
	add("Crystal Palace", false, "Кристал Пэлас", "Кристал Пэлэс")
	add("Everton", false, "Эвертон")
	add("Fulham", false, "Фулхэм")
	add("Ipswich Town", false, "Ипсвич", "Ипсвич Таун")
	add("Leeds United", false, "Лидс", "Лидс Юнайтед")
	add("Leicester City", false, "Лестер", "Лестер Сити")
	add("Liverpool", false, "Ливерпуль")
	add("Luton Town", false, "Лутон", "Лутон Таун")
	add("Manchester City", false, "Манчестер Сити", "Ман Сити")
	add("Manchester United", false, "Манчестер Юнайтед", "Ман Юнайтед", "МЮ")
	add("Newcastle United", false, "Ньюкасл", "Ньюкасл Юнайтед")
	add("Nottingham Forest", false, "Ноттингем Форест", "Ноттингем")
	add("Sheffield United", false, "Шеффилд Юнайтед")
	add("Southampton", false, "Саутгемптон")
	add("Sunderland", false, "Сандерленд")
	add("Tottenham Hotspur", false, "Тоттенхэм", "Тоттенхэм Хотспур")
	add("West Ham United", false, "Вест Хэм", "Вест Хэм Юнайтед")
	add("Wolverhampton", false, "Вулверхэмптон", "Вулверхэмптон Уондерерс")

	// --- Ла Лига (La Liga) ---
	add("Alaves", false, "Алавес", "Депортиво Алавес")
	add("Athletic Bilbao", false, "Атлетик", "Атлетик Бильбао")
	add("Atletico Madrid", false, "Атлетико", "Атлетико Мадрид")
	add("Barcelona", false, "Барселона", "Барса")
	add("Real Betis", false, "Бетис", "Реал Бетис")
	add("Celta Vigo", false, "Сельта", "Сельта Виго")
	add("Espanyol", false, "Эспаньол")
	add("Getafe", false, "Хетафе")
	add("Girona", false, "Жирона")
	add("Las Palmas", false, "Лас Пальмас")
	add("Leganes", false, "Леганес")
	add("Mallorca", false, "Мальорка")
	add("Osasuna", false, "Осасуна")
	add("Rayo Vallecano", false, "Райо Вальекано")
	add("Real Madrid", false, "Реал Мадрид", "Реал")
	add("Real Sociedad", false, "Реал Сосьедад", "Сосьедад")
	add("Real Valladolid", false, "Вальядолид", "Реал Вальядолид")
	add("Sevilla", false, "Севилья")
	add("Valencia", false, "Валенсия")
	add("Villarreal", false, "Вильярреал")
	add("Levante", false, "Леванте")
	add("Elche", false, "Эльче")
	add("Real Oviedo", false, "Овьедо", "Реал Овьедо")

	// --- Серия А (Serie A) ---
	add("Atalanta", false, "Аталанта")
	add("Bologna", false, "Болонья")
	add("Cagliari", false, "Кальяри")
	add("Como", false, "Комо")
	add("Cremonese", false, "Кремонезе")
	add("Empoli", false, "Эмполи")
	add("Fiorentina", false, "Фиорентина")
	add("Genoa", false, "Дженоа")
	add("Inter Milan", false, "Интер", "Интер Милан", "Интернационале")
	add("Juventus", false, "Ювентус")
	add("Lazio", false, "Лацио")
	add("Lecce", false, "Лечче")
	add("AC Milan", false, "Милан")
	add("Monza", false, "Монца")
	add("Napoli", false, "Наполи")
	add("Parma", false, "Парма")
	add("Pisa", false, "Пиза")
	add("AS Roma", false, "Рома")
	add("Sassuolo", false, "Сассуоло")
	add("Torino", false, "Торино")
	add("Udinese", false, "Удинезе")
	add("Venezia", false, "Венеция")
	add("Hellas Verona", false, "Верона", "Эллас Верона")

	// --- Бундеслига (Bundesliga) ---
	add("Augsburg", false, "Аугсбург")
	add("Bayer Leverkusen", false, "Байер", "Байер Леверкузен")
	add("Bayern Munich", false, "Бавария", "Бавария Мюнхен")
	add("Bochum", false, "Бохум")
	add("Borussia Dortmund", false, "Боруссия Дортмунд", "Боруссия Д")
	add("Borussia Monchengladbach", false, "Боруссия Менхенгладбах", "Боруссия М")
	add("Eintracht Frankfurt", false, "Айнтрахт", "Айнтрахт Франкфурт")
	add("Freiburg", false, "Фрайбург")
	add("Hamburg", false, "Гамбург")
	add("Heidenheim", false, "Хайденхайм")
	add("Hoffenheim", false, "Хоффенхайм")
	add("Holstein Kiel", false, "Хольштайн", "Хольштайн Киль")
	add("FC Koln", false, "Кельн", "Кёльн")
	add("RB Leipzig", false, "РБ Лейпциг", "Лейпциг")
	add("Mainz", false, "Майнц", "Майнц 05")
	add("St Pauli", false, "Санкт Паули")
	add("VfB Stuttgart", false, "Штутгарт")
	add("Union Berlin", false, "Унион", "Унион Берлин")
	add("Werder Bremen", false, "Вердер", "Вердер Бремен")
	add("Wolfsburg", false, "Вольфсбург")

	// --- Лига 1 (Ligue 1) ---
	add("Angers", false, "Анже")
	add("Auxerre", false, "Осер")
	add("Brest", false, "Брест")
	add("Le Havre", false, "Гавр")
	add("Lens", false, "Ланс")
	add("Lille", false, "Лилль")
	add("Lorient", false, "Лорьян")
	add("Lyon", false, "Лион", "Олимпик Лион")
	add("Marseille", false, "Марсель", "Олимпик Марсель")
	add("Metz", false, "Мец")
	add("Monaco", false, "Монако")
	add("Montpellier", false, "Монпелье")
	add("Nantes", false, "Нант")
	add("Nice", false, "Ницца")
	add("Paris FC", false, "Париж")
	add("PSG", false, "ПСЖ", "Пари Сен Жермен")
	add("Reims", false, "Реймс")
	add("Rennes", false, "Ренн")
	add("Saint Etienne", false, "Сент Этьен")
	add("Strasbourg", false, "Страсбур", "Страсбург")
	add("Toulouse", false, "Тулуза")

	// --- Еврокубки (UCL / UEL / UECL) ---
	add("Benfica", false, "Бенфика")
	add("Porto", false, "Порту")
	add("Sporting CP", false, "Спортинг", "Спортинг Лиссабон")
	add("Braga", false, "Брага")
	add("Ajax", false, "Аякс")
	add("PSV Eindhoven", false, "ПСВ", "ПСВ Эйндховен")
	add("Feyenoord", false, "Фейеноорд")
	add("AZ Alkmaar", false, "АЗ Алкмар", "АЗ")
	add("Twente", false, "Твенте")
	add("Celtic", false, "Селтик")
	add("Rangers", false, "Рейнджерс")
	add("Club Brugge", false, "Брюгге")
	add("Anderlecht", false, "Андерлехт")
	add("Union SG", false, "Юнион", "Юнион Сент Жилуаз")
	add("Red Bull Salzburg", false, "Зальцбург", "РБ Зальцбург")
	add("Sturm Graz", false, "Штурм", "Штурм Грац")
	add("Galatasaray", false, "Галатасарай")
	add("Fenerbahce", false, "Фенербахче")
	add("Besiktas", false, "Бешикташ")
	add("Olympiacos", false, "Олимпиакос")
	add("PAOK", false, "ПАОК")
	add("Panathinaikos", false, "Панатинаикос")
	add("AEK Athens", false, "АЕК")
	add("Young Boys", false, "Янг Бойз")
	add("Basel", false, "Базель")
	add("Sparta Prague", false, "Спарта Прага")
	add("Slavia Prague", false, "Славия Прага")
	add("Viktoria Plzen", false, "Виктория Пльзень")
	add("Shakhtar Donetsk", false, "Шахтер", "Шахтёр", "Шахтер Донецк")
	add("Dynamo Kyiv", false, "Динамо Киев")
	add("Crvena Zvezda", false, "Црвена Звезда")
	add("Dinamo Zagreb", false, "Динамо Загреб")
	add("FC Copenhagen", false, "Копенгаген")
	add("Midtjylland", false, "Мидтьюлланд")
	add("Bodo/Glimt", false, "Буде Глимт", "Будё Глимт")
	add("Malmo", false, "Мальме", "Мальмё")
	add("Ferencvaros", false, "Ференцварош")
	add("Qarabag", false, "Карабах")
	add("Slovan Bratislava", false, "Слован Братислава")
	add("Ludogorets", false, "Лудогорец")
	add("Legia Warsaw", false, "Легия")

	// --- РПЛ (Russian Premier League) ---
	add("Zenit", false, "Зенит")
	add("Spartak Moscow", false, "Спартак", "Спартак Москва")
	add("CSKA Moscow", false, "ЦСКА", "ЦСКА Москва")
	add("Dynamo Moscow", false, "Динамо Москва", "Динамо")
	add("Lokomotiv Moscow", false, "Локомотив", "Локомотив Москва")
	add("Krasnodar", false, "Краснодар")
	add("Rostov", false, "Ростов")
	add("Rubin Kazan", false, "Рубин", "Рубин Казань")
	add("Akhmat Grozny", false, "Ахмат")
	add("Krylya Sovetov", false, "Крылья Советов")
	add("Fakel Voronezh", false, "Факел")
	add("Khimki", false, "Химки")
	add("Orenburg", false, "Оренбург")
	add("Pari NN", false, "Пари НН", "Нижний Новгород")
	add("Akron Tolyatti", false, "Акрон")
	add("Dynamo Makhachkala", false, "Динамо Махачкала")
	add("Baltika", false, "Балтика")
	add("Sochi", false, "Сочи")
	add("Torpedo Moscow", false, "Торпедо", "Торпедо Москва")

	// --- Сборные (National teams — matched only in sports context) ---
	add("Russia", true, "Россия")
	add("England", true, "Англия")
	add("Spain", true, "Испания")
	add("France", true, "Франция")
	add("Germany", true, "Германия")
	add("Italy", true, "Италия")
	add("Portugal", true, "Португалия")
	add("Netherlands", true, "Нидерланды", "Голландия")
	add("Belgium", true, "Бельгия")
	add("Croatia", true, "Хорватия")
	add("Switzerland", true, "Швейцария")
	add("Austria", true, "Австрия")
	add("Denmark", true, "Дания")
	add("Sweden", true, "Швеция")
	add("Norway", true, "Норвегия")
	add("Poland", true, "Польша")
	add("Czechia", true, "Чехия")
	add("Ukraine", true, "Украина")
	add("Turkey", true, "Турция")
	add("Serbia", true, "Сербия")
	add("Scotland", true, "Шотландия")
	add("Wales", true, "Уэльс")
	add("Ireland", true, "Ирландия")
	add("Greece", true, "Греция")
	add("Romania", true, "Румыния")
	add("Hungary", true, "Венгрия")
	add("Slovakia", true, "Словакия")
	add("Slovenia", true, "Словения")
	add("Georgia", true, "Грузия")
	add("Argentina", true, "Аргентина")
	add("Brazil", true, "Бразилия")
	add("Uruguay", true, "Уругвай")
	add("Colombia", true, "Колумбия")
	add("Chile", true, "Чили")
	add("Ecuador", true, "Эквадор")
	add("Mexico", true, "Мексика")
	add("USA", true, "США")
	add("Canada", true, "Канада")
	add("Japan", true, "Япония")
	add("South Korea", true, "Южная Корея")
	add("Australia", true, "Австралия")
	add("Morocco", true, "Марокко")
	add("Senegal", true, "Сенегал")
	add("Nigeria", true, "Нигерия")
	add("Egypt", true, "Египет")

	return out
}

func normalizeSportsPhrase(s string) string {
	return strings.Join(tokenizeSports(s), " ")
}

func tokenizeSports(s string) []string {
	var tokens []string
	var buf strings.Builder
	flush := func() {
		if buf.Len() > 0 {
			tokens = append(tokens, buf.String())
			buf.Reset()
		}
	}
	for _, r := range strings.ToLower(s) {
		if r == 'ё' {
			r = 'е'
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			buf.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func hasSportsContext(tokens []string) bool {
	for i, tok := range tokens {
		if footballContextWords[tok] {
			return true
		}
		if tok == "ла" && i+1 < len(tokens) && (tokens[i+1] == "лига" || tokens[i+1] == "лиги") {
			return true
		}
		if tok == "серия" && i+1 < len(tokens) && (tokens[i+1] == "а" || tokens[i+1] == "a") {
			return true
		}
		if tok == "лига" && i+1 < len(tokens) && (tokens[i+1] == "1" || tokens[i+1] == "чемпионов" || tokens[i+1] == "европы" || tokens[i+1] == "конференций") {
			return true
		}
	}
	return false
}

// footballFixtureLabel extracts "TeamA vs TeamB" in English from Russian EPG
// fields so Lume's SportsMatcher can match Russian broadcasts to ESPN fixtures.
func footballFixtureLabel(title, subtitle, desc, category string) string {
	combined := title + " " + subtitle + " " + desc + " " + category
	allTokens := tokenizeSports(combined)
	if len(allTokens) < 2 {
		return ""
	}
	sportCtx := hasSportsContext(allTokens)

	// Search title + subtitle first (higher signal), then description head.
	primary := tokenizeSports(title + " " + subtitle)
	teams := extractFootballTeams(primary, sportCtx)
	if len(teams) < 2 && sportCtx && desc != "" {
		teams = extractFootballTeams(tokenizeSports(title+" "+subtitle+" "+desc), true)
	}
	if len(teams) < 2 {
		return ""
	}
	// Without explicit sports context, require two club names (never national teams)
	// and a match separator in title/subtitle to avoid false positives.
	if !sportCtx {
		head := title + " " + subtitle
		if !strings.Contains(head, " - ") && !strings.Contains(head, " — ") && !strings.Contains(head, " – ") && !strings.Contains(strings.ToLower(head), " vs ") {
			return ""
		}
	}
	return teams[0] + " vs " + teams[1]
}

func extractFootballTeams(tokens []string, allowNational bool) []string {
	var found []string
	seen := map[string]bool{}
	for i := 0; i < len(tokens); {
		matched := false
		for n := 3; n >= 1; n-- {
			if i+n > len(tokens) {
				continue
			}
			phrase := strings.Join(tokens[i:i+n], " ")
			entry, ok := footballTeams[phrase]
			if !ok {
				continue
			}
			if entry.national && !allowNational {
				continue
			}
			if !seen[entry.en] {
				seen[entry.en] = true
				found = append(found, entry.en)
				if len(found) == 2 {
					return found
				}
			}
			i += n
			matched = true
			break
		}
		if !matched {
			i++
		}
	}
	return found
}

// copyProgrammeElement copies a <programme> element while enriching Russian
// football broadcasts with English team names in <sub-title> (or <desc>) for
// Lume's Sports Hub matcher.
func copyProgrammeElement(dec *xml.Decoder, enc *xml.Encoder, start xml.StartElement) error {
	tokens := make([]xml.Token, 0, 24)
	tokens = append(tokens, start)

	var title, subtitle, desc, category strings.Builder
	hasSubtitle := false
	descCharIdx := -1
	curTag := ""
	depth := 1

	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		tok = xml.CopyToken(tok)
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 {
				curTag = t.Name.Local
				if curTag == "sub-title" {
					hasSubtitle = true
				}
			}
		case xml.EndElement:
			if depth == 2 {
				curTag = ""
			}
			depth--
		case xml.CharData:
			if depth == 2 {
				switch curTag {
				case "title":
					title.Write(t)
				case "sub-title":
					subtitle.Write(t)
				case "desc":
					if descCharIdx < 0 {
						descCharIdx = len(tokens)
					}
					desc.Write(t)
				case "category":
					category.Write(t)
					category.WriteByte(' ')
				}
			}
		}
		tokens = append(tokens, tok)
	}

	label := footballFixtureLabel(title.String(), subtitle.String(), desc.String(), category.String())
	if label != "" {
		last := len(tokens) - 1 // </programme>
		if !hasSubtitle || strings.TrimSpace(subtitle.String()) == "" {
			extra := []xml.Token{
				xml.StartElement{Name: xml.Name{Local: "sub-title"}, Attr: []xml.Attr{{Name: xml.Name{Local: "lang"}, Value: "en"}}},
				xml.CharData(label),
				xml.EndElement{Name: xml.Name{Local: "sub-title"}},
			}
			tokens = append(tokens[:last], append(extra, tokens[last])...)
		} else if descCharIdx >= 0 {
			orig := string(tokens[descCharIdx].(xml.CharData))
			tokens[descCharIdx] = xml.CharData(label + ". " + orig)
		} else {
			extra := []xml.Token{
				xml.StartElement{Name: xml.Name{Local: "desc"}, Attr: []xml.Attr{{Name: xml.Name{Local: "lang"}, Value: "en"}}},
				xml.CharData(label),
				xml.EndElement{Name: xml.Name{Local: "desc"}},
			}
			tokens = append(tokens[:last], append(extra, tokens[last])...)
		}
	}

	for _, tok := range tokens {
		if err := enc.EncodeToken(tok); err != nil {
			return err
		}
	}
	return nil
}
