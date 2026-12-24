package main

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFootballFixtureLabel(t *testing.T) {
	cases := []struct {
		name     string
		title    string
		subtitle string
		desc     string
		category string
		want     string
	}{
		{
			name:  "EPL with separator",
			title: "Футбол. АПЛ. Арсенал - Челси",
			want:  "Arsenal vs Chelsea",
		},
		{
			name:  "La Liga multi-word teams",
			title: "Реал Мадрид — Реал Сосьедад",
			want:  "Real Madrid vs Real Sociedad",
		},
		{
			name:  "Bundesliga ё normalization",
			title: "Чемпионат Германии. Бавария - Кёльн",
			want:  "Bayern Munich vs FC Koln",
		},
		{
			name:  "UCL clubs",
			title: "Лига чемпионов. ПСЖ - Будё-Глимт",
			want:  "PSG vs Bodo/Glimt",
		},
		{
			name:  "RPL clubs",
			title: "РПЛ. Спартак - Зенит",
			want:  "Spartak Moscow vs Zenit",
		},
		{
			name:  "National teams with football context",
			title: "Футбол. Лига наций. Испания - Франция",
			want:  "Spain vs France",
		},
		{
			name:  "News mentioning countries must not match",
			title: "Новости. Россия и Франция обсудили визит",
			desc:  "Отношения Германии и Италии.",
			want:  "",
		},
		{
			name:  "Movie mentioning single club name must not match",
			title: "Венеция в огне",
			want:  "",
		},
	}
	for _, tc := range cases {
		if got := footballFixtureLabel(tc.title, tc.subtitle, tc.desc, tc.category); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWriteFilteredXMLTVEnrichesFootballEPG(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.xml")
	dst := filepath.Join(dir, "out.xml.gz")
	xmlBody := `<?xml version="1.0" encoding="UTF-8"?>
<tv>
  <channel id="1"><display-name>Матч! Футбол 1</display-name></channel>
  <programme start="20261224180000 +0300" stop="20261224200000 +0300" channel="1">
    <title lang="ru">Футбол. АПЛ. Манчестер Сити - Ливерпуль</title>
    <desc lang="ru">Прямая трансляция.</desc>
  </programme>
  <programme start="20261224200000 +0300" stop="20261224220000 +0300" channel="1">
    <title lang="ru">Футбол. Серия А. Интер - Ювентус</title>
    <sub-title lang="ru">18-й тур</sub-title>
    <desc lang="ru">Центральный матч тура.</desc>
  </programme>
  <programme start="20261224220000 +0300" stop="20261224230000 +0300" channel="1">
    <title lang="ru">Новости. Россия - Франция</title>
  </programme>
</tv>`
	if err := os.WriteFile(src, []byte(xmlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := writeFilteredXMLTV(src, dst, []epgChannel{{ID: "1", Names: []string{"Матч! Футбол 1"}}})
	if err != nil || n != 3 {
		t.Fatalf("writeFilteredXMLTV: n=%d err=%v", n, err)
	}
	f, err := os.Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	raw, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	out := string(raw)
	if !strings.Contains(out, `<sub-title lang="en">Manchester City vs Liverpool</sub-title>`) {
		t.Fatalf("missing injected subtitle:\n%s", out)
	}
	if !strings.Contains(out, `<desc lang="ru">Inter Milan vs Juventus. Центральный матч тура.</desc>`) {
		t.Fatalf("missing prepended desc:\n%s", out)
	}
	if strings.Contains(out, "Russia vs France") {
		t.Fatalf("unexpected match on non-sports news:\n%s", out)
	}
}
