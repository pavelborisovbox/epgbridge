package main

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilterXMLTVKeepsMatchedProgrammes(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "epg.xml")
	dst := filepath.Join(dir, "epg.xml.gz")
	xml := `<?xml version="1.0" encoding="utf-8"?>
<tv>
<channel id="2471">
  <display-name lang="ru">РЖД ТВ</display-name>
  <icon src="http://epg.one/img2/2471.png" />
</channel>
<channel id="1">
  <display-name>Другой</display-name>
</channel>
<programme start="20261223080000 +0300" stop="20261223090000 +0300" channel="2471">
  <title>Новости</title>
</programme>
<programme start="20261223080000 +0300" stop="20261223090000 +0300" channel="1">
  <title>Лишнее</title>
</programme>
</tv>`
	if err := os.WriteFile(src, []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}

	channels, err := parseXMLTVChannels(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(channels) != 2 || channels[0].ID != "2471" || channels[0].Icon == "" {
		t.Fatalf("channels: %+v", channels)
	}

	n, err := writeFilteredXMLTV(src, dst, []epgChannel{{
		ID:    "2471",
		Names: []string{"РЖД ТВ"},
		Icon:  "http://tvbox.local:8080/logo/9118",
	}})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("programmes %d", n)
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
	if !strings.Contains(out, `channel="2471"`) || !strings.Contains(out, "Новости") {
		t.Fatalf("kept programme missing:\n%s", out)
	}
	if !strings.Contains(out, `src="http://tvbox.local:8080/logo/9118"`) {
		t.Fatalf("local icon missing:\n%s", out)
	}
	if strings.Contains(out, "Лишнее") || strings.Contains(out, `id="1"`) {
		t.Fatalf("unmatched data leaked:\n%s", out)
	}
}

func TestFilterXMLTVNamespacesSourceIDs(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "epg.xml")
	dst := filepath.Join(dir, "epg.xml.gz")
	xml := `<?xml version="1.0" encoding="utf-8"?>
<tv>
<channel id="2471">
  <display-name>РЖД ТВ</display-name>
</channel>
<programme start="20261223080000 +0300" stop="20261223090000 +0300" channel="2471">
  <title>Новости</title>
</programme>
</tv>`
	if err := os.WriteFile(src, []byte(xml), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := writeFilteredXMLTVSources([]epgSourceFile{{Path: src, SourceID: "guide1"}}, dst, []epgChannel{{
		ID:    "guide1:2471",
		Names: []string{"РЖД ТВ"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("programmes %d", n)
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
	if !strings.Contains(out, `id="guide1:2471"`) || !strings.Contains(out, `channel="guide1:2471"`) {
		t.Fatalf("namespaced ids missing:\n%s", out)
	}
}
