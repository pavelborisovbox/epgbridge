package main

import (
	"fmt"
	"io"
	"time"
)

type progressFunc func(done, total int64)

type countReader struct {
	r      io.Reader
	n      int64
	report func(int64)
	last   time.Time
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	if n > 0 {
		c.n += int64(n)
		if c.report != nil && (err != nil || time.Since(c.last) >= 200*time.Millisecond) {
			c.last = time.Now()
			c.report(c.n)
		}
	}
	return n, err
}

func copyWithProgress(dst io.Writer, src io.Reader, total int64, report progressFunc) error {
	buf := make([]byte, 256*1024)
	var done int64
	var last time.Time
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return werr
			}
			done += int64(n)
			if report != nil && (err != nil || time.Since(last) >= 200*time.Millisecond) {
				last = time.Now()
				report(done, total)
			}
		}
		if err == io.EOF {
			if report != nil {
				report(done, total)
			}
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func percentOf(done, total int64) int {
	if total <= 0 {
		return -1
	}
	p := int(done * 100 / total)
	if p < 0 {
		return 0
	}
	if p > 99 {
		return 99
	}
	return p
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f ГБ", float64(n)/float64(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f МБ", float64(n)/float64(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.0f КБ", float64(n)/float64(1<<10))
	default:
		return fmt.Sprintf("%d Б", n)
	}
}

func formatCount(n int) string {
	s := fmt.Sprintf("%d", n)
	if n < 1000 {
		return s
	}
	var out []byte
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ' ')
		}
		out = append(out, byte(c))
	}
	return string(out)
}

func (a *app) setEPGProgress(stage, detail string, percent int) {
	a.mu.Lock()
	a.status.EPGStage = stage
	a.status.EPGDetail = detail
	a.status.EPGPercent = percent
	a.mu.Unlock()
}

func (a *app) setPlaylistProgress(stage, detail string, percent int) {
	a.mu.Lock()
	a.status.PlaylistStage = stage
	a.status.PlaylistDetail = detail
	a.status.PlaylistPercent = percent
	a.mu.Unlock()
}

func (a *app) clearEPGProgress() {
	a.setEPGProgress("", "", 0)
}

func (a *app) clearPlaylistProgress() {
	a.setPlaylistProgress("", "", 0)
}
