package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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

func TestJevReadPoleTagUsesOrdinalPositions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Questions map[string]struct{ Instructions string }
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode Jev request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		for key, position := range map[string]string{"c0": "first", "c1": "second", "c9": "tenth"} {
			if got := request.Questions[key].Instructions; !strings.Contains(got, "the "+position+" character") {
				t.Errorf("question %s = %q, want %s character", key, got, position)
			}
		}
		_, _ = io.WriteString(w, `{"answers":{"length":{"choice":"4"},"c0":{"choice":"F"},"c1":{"choice":"W"},"c2":{"choice":"5"},"c3":{"choice":"6"}}}`)
	}))
	defer server.Close()

	j := Jev{Base: server.URL}
	tag, err := j.ReadPoleTag(context.Background(), []byte("fixture"), "png")
	if err != nil || tag != "FW56" {
		t.Fatalf("ReadPoleTag = %q, %v, want FW56", tag, err)
	}
}
