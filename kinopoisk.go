package main

import "strings"

// Kinopoisk is used only for the age check of the kids playlist and for
// validating the API key in settings. Artwork is provided by Lume itself.

const defaultKinopoiskBaseURL = "https://kinopoiskapiunofficial.tech"

type kinopoiskSearchResponse struct {
	Films []kinopoiskFilm `json:"films"`
}

type kinopoiskFilm struct {
	FilmID           int    `json:"filmId"`
	NameRU           string `json:"nameRu"`
	NameEN           string `json:"nameEn"`
	NameOriginal     string `json:"nameOriginal"`
	Type             string `json:"type"`
	Year             any    `json:"year"`
	PosterURL        string `json:"posterUrl"`
	PosterURLPreview string `json:"posterUrlPreview"`
}

func (a *app) kinopoiskBaseURL() string {
	if strings.TrimSpace(a.currentConfig().KinopoiskBaseURL) != "" {
		return a.currentConfig().KinopoiskBaseURL
	}
	return defaultKinopoiskBaseURL
}
