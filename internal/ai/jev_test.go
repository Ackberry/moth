package ai

import "testing"

func TestPoleTagFromAnswers(t *testing.T) {
	got := poleTagFromAnswers(map[string]jevAnswer{
		"length": {Choice: "4"},
		"c0":     {Choice: "F"},
		"c1":     {Choice: "W"},
		"c2":     {Choice: "5"},
		"c3":     {Choice: "6"},
	})
	if got != "FW56" {
		t.Fatalf("got %q", got)
	}
	if poleTagFromAnswers(map[string]jevAnswer{"length": {Choice: "0"}}) != "" {
		t.Fatal("expected no tag")
	}
}
