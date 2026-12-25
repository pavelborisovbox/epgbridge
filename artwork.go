package main

import "strings"

func betterPosterURL(value string) string {
	return strings.ReplaceAll(value, "/posters/l/", "/posters/h/")
}

func isPortalPoster(value string) bool {
	return strings.Contains(value, "/posters/l/") || strings.Contains(value, "/posters/h/")
}
