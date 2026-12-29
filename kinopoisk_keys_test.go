package main

import "testing"

func TestParseKinopoiskKeys(t *testing.T) {
	got := parseKinopoiskKeys(" kp-one, kp-two;kp-one\nkp-three ")
	if len(got) != 3 || got[0] != "kp-one" || got[1] != "kp-two" || got[2] != "kp-three" {
		t.Fatalf("keys = %v", got)
	}
	cfg := config{KinopoiskAPIKey: "legacy-key"}
	if keys := cfg.kinopoiskKeys(); len(keys) != 1 || keys[0] != "legacy-key" {
		t.Fatalf("legacy keys = %v", keys)
	}
}
