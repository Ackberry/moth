package mail

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestRecentMessagesReadsThreadAndMessagePages(t *testing.T) {
	const path = "/v0/inboxes/moth@example.test/threads"
	after := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	type page struct{ path, token string }
	fixtures := map[page]string{
		{path, ""}:           `{"threads":[{"thread_id":"first"}],"next_page_token":"threads+2="}`,
		{path, "threads+2="}: `{"threads":[{"thread_id":"second"}]}`,
		{path + "/first", ""}: `{
			"messages":[
				{"message_id":"<closure=3@example.test>","timestamp":"2026-11-28T12:30:00Z","extracted_text":"The repair is complete."},
				{"message_id":"sent","timestamp":"2026-11-28T12:31:00Z","from":"moth@example.test"},
				{"message_id":"sent-alias","timestamp":"2026-11-28T12:32:00Z","from":"alias@example.test","labels":["sent"]},
				{"message_id":"blocked","timestamp":"2026-11-28T12:33:00Z","labels":["blocked"]}
			],
			"next_page_token":"messages+2="
		}`,
		{path + "/first", "messages+2="}: `{
			"messages":[
				{"message_id":"old","timestamp":"2026-11-27T12:00:00Z"},
				{"message_id":"receipt","timestamp":"2026-11-28T12:05:00Z","from":"Desk <desk@example.test>","text":"We received your report."}
			],
			"next_page_token":"older-than-lookback"
		}`,
		{path + "/second", ""}: `{"messages":[{"message_id":"progress","timestamp":"2026-11-28T12:15:00Z","preview":"Crew assigned."}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == path && (q.Get("after") != after.Format(time.RFC3339Nano) || q.Get("ascending") != "true") {
			t.Errorf("unexpected thread list query %s", r.URL.RawQuery)
		}
		body, ok := fixtures[page{r.URL.Path, q.Get("page_token")}]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("unexpected AgentMail request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, body)
	}))
	defer srv.Close()

	client := &Client{Base: srv.URL, InboxID: "moth@example.test", HTTP: srv.Client()}
	messages, err := client.RecentMessages(context.Background(), after)
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]string)
	for _, msg := range messages {
		got[msg.ID] = msg.Body()
	}
	want := map[string]string{
		"<closure=3@example.test>": "The repair is complete.",
		"receipt":                  "We received your report.",
		"progress":                 "Crew assigned.",
	}
	if len(messages) != len(want) || !reflect.DeepEqual(got, want) {
		t.Fatalf("messages = %v; want %v", got, want)
	}
}

func TestRecentMessagesFailsOnIncompletePage(t *testing.T) {
	const path = "/v0/inboxes/moth@example.test/threads"
	for _, tt := range []struct {
		name string
		code int
		body string
	}{
		{"thread fetch fails", http.StatusBadGateway, "private inbox response"},
		{"missing message collection", http.StatusOK, `{"subject":"private inbox response"}`},
		{"missing message ID", http.StatusOK, `{"messages":[{"timestamp":"2026-11-28T12:30:00Z"}]}`},
		{"repeated page token", http.StatusOK, `{"messages":[],"next_page_token":"same"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case path:
					fmt.Fprint(w, `{"threads":[{"thread_id":"first"},{"thread_id":"second"}]}`)
				case path + "/first":
					fmt.Fprint(w, `{"messages":[{"message_id":"first","timestamp":"2026-11-28T12:30:00Z"}]}`)
				case path + "/second":
					w.WriteHeader(tt.code)
					fmt.Fprint(w, tt.body)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			client := &Client{Base: srv.URL, InboxID: "moth@example.test", HTTP: srv.Client()}
			messages, err := client.RecentMessages(context.Background(), time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC))
			if err == nil || len(messages) != 0 {
				t.Fatalf("RecentMessages returned %d messages, err = %v; want no messages and an error", len(messages), err)
			}
			if strings.Contains(err.Error(), "private inbox response") {
				t.Fatalf("unexpected error %q", err)
			}
		})
	}
}
