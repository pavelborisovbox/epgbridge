package main

import (
	"context"
	"strings"
)

func (a *app) applyEpisodeArtwork(ctx context.Context, details seriesDetails) seriesDetails {
	details.Info.Cover = betterPosterURL(details.Info.Cover)
	details = a.applyTMDBStills(ctx, details)
	details = a.applyKinopoiskArtwork(ctx, details)
	details = a.applyOMDbStills(ctx, details)
	return details
}

func applySeriesMeta(details seriesDetails, entry tmdbEntry) seriesDetails {
	out := details
	out.Episodes = append([]episode(nil), details.Episodes...)
	if entry.Poster != "" && (strings.TrimSpace(out.Info.Cover) == "" || isPortalPoster(out.Info.Cover)) {
		out.Info.Cover = entry.Poster
	}
	if entry.Backdrop != "" && strings.TrimSpace(out.Info.Backdrop) == "" {
		out.Info.Backdrop = entry.Backdrop
	}
	if strings.TrimSpace(out.Info.Plot) == "" && entry.Plot != "" {
		out.Info.Plot = entry.Plot
	}
	titleSeason := seriesArtworkSeasonHint(details)
	for i, ep := range out.Episodes {
		season := ep.Season
		if titleSeason > 0 {
			season = titleSeason
		}
		key := stillKey(season, ep.EpisodeNum)
		if url := entry.Stills[key]; url != "" && episodeNeedsArtwork(out.Episodes[i], details.Info.Cover) {
			out.Episodes[i].Icon = url
		}
		if plot := entry.Plots[key]; plot != "" && strings.TrimSpace(out.Episodes[i].Plot) == "" {
			out.Episodes[i].Plot = plot
		}
		if title := entry.Titles[key]; title != "" && isGenericEpisodeTitle(out.Episodes[i].Title) {
			out.Episodes[i].Title = title
		}
	}
	return out
}

func isGenericEpisodeTitle(title string) bool {
	title = strings.TrimSpace(strings.ToLower(title))
	return title == "" || strings.HasPrefix(title, "серия ") || strings.HasPrefix(title, "episode ")
}

func betterPosterURL(value string) string {
	return strings.ReplaceAll(value, "/posters/l/", "/posters/h/")
}

func episodeNeedsArtwork(ep episode, seriesCover string) bool {
	icon := strings.TrimSpace(ep.Icon)
	cover := strings.TrimSpace(seriesCover)
	return icon == "" || icon == cover || icon == betterPosterURL(cover) || isPortalPoster(icon)
}

func isPortalPoster(value string) bool {
	return strings.Contains(value, "/posters/l/") || strings.Contains(value, "/posters/h/")
}

func artworkCacheCovers(entry tmdbEntry, details seriesDetails) bool {
	if entry.Miss {
		return true
	}
	needed := map[int]bool{}
	for _, ep := range details.Episodes {
		season := ep.Season
		if season <= 0 {
			season = 1
		}
		needed[season] = true
	}
	if len(needed) == 0 {
		return true
	}
	have := map[int]bool{}
	for _, season := range entry.Seasons {
		if season > 0 {
			have[season] = true
		}
	}
	if len(have) == 0 && entry.Season > 0 {
		have[entry.Season] = true
	}
	if len(have) == 0 {
		return len(needed) == 1
	}
	for season := range needed {
		if !have[season] {
			return false
		}
	}
	return true
}

func overlayEpisodeImages(details seriesDetails, stills map[string]string) seriesDetails {
	if len(stills) == 0 {
		return details
	}
	out := details
	out.Episodes = append([]episode(nil), details.Episodes...)
	titleSeason := seriesArtworkSeasonHint(details)
	for i, ep := range out.Episodes {
		if !episodeNeedsArtwork(ep, details.Info.Cover) {
			continue
		}
		season := ep.Season
		if titleSeason > 0 {
			season = titleSeason
		}
		if url := stills[stillKey(season, ep.EpisodeNum)]; url != "" {
			out.Episodes[i].Icon = url
		} else if url := stills[stillKey(0, ep.EpisodeNum)]; url != "" {
			out.Episodes[i].Icon = url
		} else if url := stills["*"]; url != "" {
			out.Episodes[i].Icon = url
		}
	}
	return out
}
