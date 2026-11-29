package mail

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Message contains the AgentMail fields shared by webhook delivery and inbox reads.
type Message struct {
	ID            string    `json:"message_id"`
	InboxID       string    `json:"inbox_id"`
	Labels        []string  `json:"labels"`
	From          string    `json:"from"`
	Subject       string    `json:"subject"`
	Timestamp     time.Time `json:"timestamp"`
	ExtractedText string    `json:"extracted_text"`
	Text          string    `json:"text"`
	Preview       string    `json:"preview"`
}

// Body prefers the current reply over full text that may contain quoted earlier replies.
func (m Message) Body() string {
	return firstNonEmpty(m.ExtractedText, m.Text, m.Preview)
}

// Mailer reads incoming AgentMail messages and can send plain-text mail.
type Mailer interface {
	Configured() bool
	RecentMessages(ctx context.Context, after time.Time) ([]Message, error)
	Send(ctx context.Context, to, subject, text string) error
}

// Client calls AgentMail through a Sprites gateway or, with a key, the public API.
type Client struct {
	Base    string
	InboxID string
	APIKey  string
	HTTP    *http.Client
}

// Configured reports whether list and send calls can be made.
func (c *Client) Configured() bool {
	return c != nil && c.Base != "" && c.InboxID != ""
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

// RecentMessages reads messages from updated threads. The Sprite gateway supports
// thread URLs and rejects message IDs containing "=" in request paths.
func (c *Client) RecentMessages(ctx context.Context, after time.Time) ([]Message, error) {
	if !c.Configured() {
		return nil, errors.New("agentmail is not configured")
	}
	path := "/v0/inboxes/" + url.PathEscape(c.InboxID) + "/threads"
	q := url.Values{"ascending": {"true"}}
	if !after.IsZero() {
		q.Set("after", after.UTC().Format(time.RFC3339Nano))
	}
	type thread struct {
		ID string `json:"thread_id"`
	}
	threads, err := readPages[thread](ctx, c, path, q, "threads", nil)
	if err != nil {
		return nil, fmt.Errorf("list threads: %w", err)
	}
	var out []Message
	for _, th := range threads {
		if th.ID == "" {
			return nil, errors.New("agentmail returned a thread without an ID")
		}
		// Thread pages start with the newest page. Within a page, the oldest message is first.
		messages, err := readPages(ctx, c, path+"/"+url.PathEscape(th.ID), url.Values{}, "messages", func(page []Message) bool {
			return len(page) > 0 && !page[0].Timestamp.IsZero() && page[0].Timestamp.Before(after)
		})
		if err != nil {
			return nil, fmt.Errorf("read thread messages: %w", err)
		}
		for _, msg := range messages {
			if !msg.incoming(c.InboxID) {
				continue
			}
			if msg.Timestamp.IsZero() {
				return nil, errors.New("agentmail returned a message without a timestamp")
			}
			if msg.Timestamp.Before(after) {
				continue
			}
			if strings.TrimSpace(msg.ID) == "" {
				return nil, errors.New("agentmail returned a message without an ID")
			}
			out = append(out, msg)
		}
	}
	return out, nil
}

// incoming excludes sent mail and messages outside the normal received event.
func (m Message) incoming(inboxID string) bool {
	if strings.EqualFold(EmailAddress(m.From), inboxID) {
		return false
	}
	for _, label := range m.Labels {
		switch label {
		case "sent", "spam", "blocked", "unauthenticated", "trash":
			return false
		}
	}
	return true
}

// readPages validates every page so a partial or malformed response cannot advance a poll.
func readPages[T any](ctx context.Context, c *Client, path string, q url.Values, collection string, stop func([]T) bool) ([]T, error) {
	q.Set("limit", "25")
	seen := make(map[string]bool)
	var out []T
	for {
		raw, err := c.do(ctx, http.MethodGet, path+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		var envelope struct {
			Threads  []T    `json:"threads"`
			Messages []T    `json:"messages"`
			Next     string `json:"next_page_token"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, errors.New("invalid AgentMail page")
		}
		items := envelope.Threads
		if collection == "messages" {
			items = envelope.Messages
		}
		if items == nil {
			return nil, fmt.Errorf("AgentMail page missing %s", collection)
		}
		out = append(out, items...)
		if envelope.Next == "" || (stop != nil && stop(items)) {
			return out, nil
		}
		if seen[envelope.Next] {
			return nil, errors.New("AgentMail repeated a page token")
		}
		seen[envelope.Next] = true
		q.Set("page_token", envelope.Next)
	}
}

// Send posts a new message. It does not call the reply-by-message-id route.
func (c *Client) Send(ctx context.Context, to, subject, text string) error {
	if !c.Configured() {
		return fmt.Errorf("agentmail is not configured")
	}
	payload, err := json.Marshal(map[string]string{
		"to":      to,
		"subject": subject,
		"text":    text,
	})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, http.MethodPost, "/v0/inboxes/"+url.PathEscape(c.InboxID)+"/messages/send", payload)
	return err
}

func (c *Client) do(ctx context.Context, method, path string, payload []byte) ([]byte, error) {
	var rdr io.Reader
	if payload != nil {
		rdr = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, rdr)
	if err != nil {
		return nil, errors.New("invalid AgentMail request URL")
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	// The Sprites gateway attaches the stored key. A direct api.agentmail.to call needs the header.
	if c.APIKey != "" && !strings.Contains(c.Base, "api.sprites.dev") {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.client().Do(req)
	if err != nil {
		// The transport error can contain the gateway URL.
		return nil, errors.New("AgentMail request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("agentmail HTTP %d", resp.StatusCode)
	}
	const maxResponse = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return nil, errors.New("could not read AgentMail response")
	}
	if len(body) > maxResponse {
		return nil, errors.New("AgentMail response exceeds the size limit")
	}
	return body, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
