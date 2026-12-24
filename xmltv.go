package main

import (
	"bufio"
	"compress/gzip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"strings"
)

type epgChannel struct {
	ID    string
	Names []string
	Icon  string
}

type xmltvChannel struct {
	ID    string   `xml:"id,attr"`
	Names []string `xml:"display-name"`
	Icon  xmlIcon  `xml:"icon"`
}

type xmlIcon struct {
	Src string `xml:"src,attr"`
}

func openMaybeGzip(path string) (io.ReadCloser, error) {
	rc, _, err := openMaybeGzipProgress(path, nil)
	return rc, err
}

func openMaybeGzipProgress(path string, report func(int64)) (io.ReadCloser, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	total := int64(0)
	if info, statErr := f.Stat(); statErr == nil {
		total = info.Size()
	}
	var src io.Reader = f
	if report != nil {
		src = &countReader{r: f, report: report}
	}
	br := bufio.NewReader(src)
	magic, _ := br.Peek(2)
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			f.Close()
			return nil, 0, err
		}
		return &gzipFile{gz: gz, f: f}, total, nil
	}
	return &readerFile{r: br, f: f}, total, nil
}

type gzipFile struct {
	gz *gzip.Reader
	f  *os.File
}

func (g *gzipFile) Read(p []byte) (int, error) { return g.gz.Read(p) }
func (g *gzipFile) Close() error {
	g.gz.Close()
	return g.f.Close()
}

type readerFile struct {
	r io.Reader
	f *os.File
}

func (r *readerFile) Read(p []byte) (int, error) { return r.r.Read(p) }
func (r *readerFile) Close() error               { return r.f.Close() }

func parseXMLTVChannels(path string) ([]epgChannel, error) {
	rc, err := openMaybeGzip(path)
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	dec.Strict = false
	var channels []epgChannel
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "channel":
			var raw xmltvChannel
			if err := dec.DecodeElement(&raw, &start); err != nil {
				return nil, err
			}
			ch := epgChannel{ID: strings.TrimSpace(raw.ID), Icon: strings.TrimSpace(raw.Icon.Src)}
			for _, name := range raw.Names {
				name = strings.TrimSpace(name)
				if name != "" {
					ch.Names = append(ch.Names, name)
				}
			}
			if ch.ID != "" {
				channels = append(channels, ch)
			}
		case "programme":
			if len(channels) == 0 {
				return nil, fmt.Errorf("xmltv has no channels")
			}
			return channels, nil
		}
	}
	if len(channels) == 0 {
		return nil, fmt.Errorf("xmltv has no channels")
	}
	return channels, nil
}

type epgSourceFile struct {
	Path     string
	SourceID string
}

type epgFilterProgress func(programmes int, read, total int64)

func writeFilteredXMLTV(srcPath, dstPath string, keep []epgChannel) (int, error) {
	return writeFilteredXMLTVSources([]epgSourceFile{{Path: srcPath}}, dstPath, keep)
}

func writeFilteredXMLTVSources(sources []epgSourceFile, dstPath string, keep []epgChannel) (int, error) {
	return writeFilteredXMLTVSourcesProgress(sources, dstPath, keep, nil)
}

func writeFilteredXMLTVSourcesProgress(sources []epgSourceFile, dstPath string, keep []epgChannel, progress epgFilterProgress) (int, error) {
	keepByID := map[string]epgChannel{}
	order := make([]epgChannel, 0, len(keep))
	for _, ch := range keep {
		if ch.ID == "" {
			continue
		}
		if _, exists := keepByID[ch.ID]; exists {
			continue
		}
		keepByID[ch.ID] = ch
		order = append(order, ch)
	}

	tmp := dstPath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}

	gz := gzip.NewWriter(out)
	bw := bufio.NewWriterSize(gz, 256*1024)
	if _, err := io.WriteString(bw, xml.Header); err != nil {
		cleanupFailed(out, tmp)
		return 0, err
	}
	if _, err := io.WriteString(bw, "<tv generator-info-name=\"epgbridge\">\n"); err != nil {
		cleanupFailed(out, tmp)
		return 0, err
	}

	for _, ch := range order {
		if err := writeXMLTVChannel(bw, ch); err != nil {
			cleanupFailed(out, tmp)
			return 0, err
		}
	}

	enc := xml.NewEncoder(bw)
	programmes := 0
	var readTotal, sizeTotal int64
	for _, src := range sources {
		if info, err := os.Stat(src.Path); err == nil {
			sizeTotal += info.Size()
		}
	}
	for _, src := range sources {
		n, read, err := appendFilteredProgrammes(src, keepByID, enc, func(current int, read int64) {
			if progress != nil {
				progress(programmes+current, readTotal+read, sizeTotal)
			}
		})
		if err != nil {
			cleanupFailed(out, tmp)
			return 0, err
		}
		programmes += n
		readTotal += read
		if progress != nil {
			progress(programmes, readTotal, sizeTotal)
		}
	}
	if err := enc.Flush(); err != nil {
		cleanupFailed(out, tmp)
		return 0, err
	}
	if _, err := io.WriteString(bw, "</tv>\n"); err != nil {
		cleanupFailed(out, tmp)
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		cleanupFailed(out, tmp)
		return 0, err
	}
	if err := gz.Close(); err != nil {
		cleanupFailed(out, tmp)
		return 0, err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return 0, err
	}
	if err := os.Rename(tmp, dstPath); err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return programmes, nil
}

func appendFilteredProgrammes(src epgSourceFile, keepByID map[string]epgChannel, enc *xml.Encoder, report func(int, int64)) (int, int64, error) {
	var read int64
	programmes := 0
	rc, total, err := openMaybeGzipProgress(src.Path, func(n int64) {
		read = n
		if report != nil {
			report(programmes, n)
		}
	})
	if err != nil {
		return 0, 0, err
	}
	defer rc.Close()

	dec := xml.NewDecoder(rc)
	dec.Strict = false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, read, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local != "programme" {
			continue
		}
		channelID := attrValue(start, "channel")
		mapped := channelID
		if src.SourceID != "" {
			mapped = epgChannelID(src.SourceID, channelID)
		}
		if _, ok := keepByID[mapped]; !ok {
			if err := skipElement(dec); err != nil {
				return 0, read, err
			}
			continue
		}
		start = rewriteAttr(start, "channel", mapped)
		if err := copyProgrammeElement(dec, enc, start); err != nil {
			return 0, read, err
		}
		programmes++
		if report != nil && programmes%2000 == 0 {
			report(programmes, read)
		}
	}
	if report != nil {
		if total > 0 {
			report(programmes, total)
			read = total
		} else {
			report(programmes, read)
		}
	}
	return programmes, read, nil
}

func rewriteAttr(start xml.StartElement, name, value string) xml.StartElement {
	attrs := make([]xml.Attr, len(start.Attr))
	copy(attrs, start.Attr)
	for i := range attrs {
		if attrs[i].Name.Local == name {
			attrs[i].Value = value
			start.Attr = attrs
			return start
		}
	}
	start.Attr = append(attrs, xml.Attr{Name: xml.Name{Local: name}, Value: value})
	return start
}

func prefixEPGChannels(sourceID string, channels []epgChannel) []epgChannel {
	if sourceID == "" {
		return channels
	}
	out := make([]epgChannel, len(channels))
	for i, ch := range channels {
		ch.ID = epgChannelID(sourceID, ch.ID)
		out[i] = ch
	}
	return out
}

func writeXMLTVChannel(w io.Writer, ch epgChannel) error {
	if _, err := fmt.Fprintf(w, "  <channel id=%q>\n", ch.ID); err != nil {
		return err
	}
	names := ch.Names
	if len(names) == 0 {
		names = []string{ch.ID}
	}
	for _, name := range names {
		if _, err := io.WriteString(w, "    <display-name>"); err != nil {
			return err
		}
		if err := xml.EscapeText(w, []byte(name)); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "</display-name>\n"); err != nil {
			return err
		}
	}
	if ch.Icon != "" {
		if _, err := fmt.Fprintf(w, "    <icon src=%q />\n", ch.Icon); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, "  </channel>\n")
	return err
}

func attrValue(start xml.StartElement, name string) string {
	for _, attr := range start.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func skipElement(dec *xml.Decoder) error {
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
	}
	return nil
}

func copyElement(dec *xml.Decoder, enc *xml.Encoder, start xml.StartElement) error {
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	depth := 1
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		}
		if err := enc.EncodeToken(tok); err != nil {
			return err
		}
	}
	return nil
}

func cleanupFailed(f *os.File, tmp string) {
	f.Close()
	os.Remove(tmp)
}
