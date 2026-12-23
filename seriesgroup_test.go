package main

import "testing"

func TestParseSeriesCard(t *testing.T) {
	card := parseSeriesCard("Укрытие. Сезон 2.")
	if card.Title != "Укрытие" || card.SeasonStart != 2 || card.Pack {
		t.Fatalf("card = %#v", card)
	}
	card = parseSeriesCard("Сабрина - маленькая ведьма. Сезон 1-7.")
	if card.Title != "Сабрина - маленькая ведьма" || card.SeasonStart != 1 || card.SeasonEnd != 7 || !card.Pack {
		t.Fatalf("pack = %#v", card)
	}
	card = parseSeriesCard("Уокер. Сезон 2. Серии 1-19")
	if card.Title != "Уокер" || card.SeasonStart != 2 || !card.Partial || card.EpisodeEnd != 19 {
		t.Fatalf("partial = %#v", card)
	}
	card = parseSeriesCard("Питт. Сезон 1. [HDR]")
	if card.Title != "Питт" || card.SeasonStart != 1 {
		t.Fatalf("hdr = %#v", card)
	}
}

func TestGroupSeriesMergesSeasons(t *testing.T) {
	grouped := groupSeries([]series{
		{ID: "97207", FID: "97207", Name: "Укрытие. Сезон 1.", Year: "2023", Plot: "бункер глубиной 144 этажа", CategoryID: "2"},
		{ID: "98256", FID: "98256", Name: "Укрытие. Сезон 1.", Year: "2023", Plot: "бункер глубиной 144 этажа", CategoryID: "2"},
		{ID: "122812", FID: "122812", Name: "Укрытие. Сезон 2.", Year: "2023", Plot: "бункер глубиной 144 этажа", CategoryID: "2"},
		{ID: "143123", FID: "143123", Name: "Укрытие. Сезон 3.", Year: "2026", Plot: "бункер глубиной 144 этажа", CategoryID: "2"},
	})
	if len(grouped.Series) != 1 {
		t.Fatalf("series = %#v", grouped.Series)
	}
	item := grouped.Series[0]
	if item.Name != "Укрытие" || item.ID != "97207" || item.Year != "2023" || item.LookupSeason != 0 {
		t.Fatalf("grouped = %#v", item)
	}
	if item.Added != "0000143123" {
		t.Fatalf("grouped added = %q", item.Added)
	}
	if grouped.GroupOf["98256"] != "97207" || grouped.GroupOf["143123"] != "97207" {
		t.Fatalf("alias = %#v", grouped.GroupOf)
	}
	if len(grouped.Parts["97207"]) != 3 {
		t.Fatalf("parts = %#v", grouped.Parts["97207"])
	}
}

func TestGroupSeriesSplitsHomonyms(t *testing.T) {
	grouped := groupSeries([]series{
		{ID: "1", Name: "Телохранитель. Сезон 1.", Year: "2018", Plot: "Дэвид Бадд ветеран войны и телохранитель правительства Великобритании"},
		{ID: "2", Name: "Телохранитель. Сезон 1.", Year: "2026", Plot: "Андрей кадровый офицер возвращается домой к жене Ксюше"},
	})
	if len(grouped.Series) != 2 {
		t.Fatalf("series = %#v", grouped.Series)
	}
	names := map[string]bool{}
	for _, item := range grouped.Series {
		names[item.Name] = true
	}
	if !names["Телохранитель (2018)"] || !names["Телохранитель (2026)"] {
		t.Fatalf("names = %#v", names)
	}
}

func TestGroupSeriesDropsOutlierDuplicateSeason(t *testing.T) {
	grouped := groupSeries([]series{
		{ID: "1", Name: "СашаТаня. Сезон 1.", Year: "2013", Plot: "молодая семья Сергеевых после института"},
		{ID: "2", Name: "СашаТаня. Сезон 10.", Year: "2010", Plot: "Алёшка идёт в школу и делать уроки"},
		{ID: "3", Name: "СашаТаня. Сезон 10.", Year: "2025", Plot: "Саша ушел в вынужденный декрет денег нет"},
		{ID: "4", Name: "СашаТаня. Сезон 11.", Year: "2022", Plot: "Сильвестр Андреевич олигарх"},
	})
	if len(grouped.Series) != 1 || grouped.Series[0].Name != "СашаТаня" {
		t.Fatalf("series = %#v", grouped.Series)
	}
	if len(grouped.Parts[grouped.Series[0].ID]) != 3 {
		t.Fatalf("parts = %#v", grouped.Parts)
	}
}

func TestGroupSeriesKeepsLateSeasonHint(t *testing.T) {
	grouped := groupSeries([]series{
		{ID: "149548", Name: "Династия. Сезон 6.", Year: "2025", Plot: "Кэррингтоны нефтяной бизнес"},
	})
	if len(grouped.Series) != 1 || grouped.Series[0].Name != "Династия" || grouped.Series[0].LookupSeason != 6 {
		t.Fatalf("grouped = %#v", grouped.Series)
	}
}

func TestRemapSeriesEpisodesUsesCardSeason(t *testing.T) {
	details := remapSeriesEpisodes(seriesDetails{
		Episodes: []episode{{ID: "1", Season: 1, EpisodeNum: 1}},
	}, series{ID: "9", Name: "Династия. Сезон 6."}, "9")
	if details.Episodes[0].Season != 6 || details.Episodes[0].SeriesID != "9" {
		t.Fatalf("episode = %#v", details.Episodes[0])
	}
}
