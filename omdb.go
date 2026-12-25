package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// OMDb is used only for the age check of the kids playlist and for
// validating the API key in settings. Artwork is provided by Lume itself.

const defaultOMDbBaseURL = "https://www.omdbapi.com/"

type omdbResponse struct {
	Response string `json:"Response"`
	Title    string `json:"Title"`
	Year     string `json:"Year"`
	Poster   string `json:"Poster"`
	Plot     string `json:"Plot"`
	IMDbID   string `json:"imdbID"`
	Type     string `json:"Type"`
}

func (a *app) omdbGET(ctx context.Context, values url.Values, dest any) error {
	endpoint := strings.TrimRight(a.omdbBaseURL(), "/") + "/?" + values.Encode()
	if strings.HasSuffix(a.omdbBaseURL(), "/") {
		endpoint = a.omdbBaseURL() + "?" + values.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	client := a.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("omdb request failed")
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("omdb response read failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("omdb http %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, dest); err != nil {
		return fmt.Errorf("omdb returned invalid json")
	}
	return nil
}

func (a *app) omdbBaseURL() string {
	if strings.TrimSpace(a.currentConfig().OMDbBaseURL) != "" {
		return a.currentConfig().OMDbBaseURL
	}
	return defaultOMDbBaseURL
}
