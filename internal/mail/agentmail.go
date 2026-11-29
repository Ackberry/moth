package mail

import (
	"bytes"
	"context"
	"encoding/json"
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

// Thread is one inbox thread, enough to match a case without fetching a message id.
type Thread struct {
	ThreadID string
	Subject  string
	Preview  string
	From     string
	When     time.Time
}

// Mailer reads an AgentMail inbox and sends plain-text mail.
// Message ids are never placed in a URL: the Sprites gateway rejects ids that contain "=".
type Mailer interface {
	Configured() bool
	Recent(ctx context.Context, after time.Time) ([]Thread, error)
	ThreadText(ctx context.Context, threadID string) (subject, body, from string, err error)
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

// Recent lists threads updated after the given time.
func (c *Client) Recent(ctx context.Context, after time.Time) ([]Thread, error) {
	if !c.Configured() {
		return nil, fmt.Errorf("agentmail is not configured")
	}
	q := url.Values{}
	q.Set("limit", "25")
	if !after.IsZero() {
		q.Set("after", after.UTC().Format(time.RFC3339))
	}
	body, err := c.do(ctx, http.MethodGet, "/v0/inboxes/"+url.PathEscape(c.InboxID)+"/threads?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	var wrap struct {
		Threads []struct {
			ThreadID  string   `json:"thread_id"`
			Subject   string   `json:"subject"`
			Preview   string   `json:"preview"`
			Senders   []string `json:"senders"`
			Timestamp string   `json:"timestamp"`
		} `json:"threads"`
	}
	if err := json.Unmarshal(body, &wrap); err != nil {
		return nil, err
	}
	out := make([]Thread, 0, len(wrap.Threads))
	for _, th := range wrap.Threads {
		from := ""
		if len(th.Senders) > 0 {
			from = th.Senders[0]
		}
		when, _ := time.Parse(time.RFC3339, th.Timestamp)
		out = append(out, Thread{
			ThreadID: th.ThreadID,
			Subject:  th.Subject,
			Preview:  th.Preview,
			From:     from,
			When:     when,
		})
	}
	return out, nil
}

// ThreadText reads a thread. It refuses thread ids that contain "=", which the gateway rejects on message ids;
// callers should fall back to the list preview in that case.
func (c *Client) ThreadText(ctx context.Context, threadID string) (string, string, string, error) {
	if !c.Configured() {
		return "", "", "", fmt.Errorf("agentmail is not configured")
	}
	if threadID == "" || strings.Contains(threadID, "=") {
		return "", "", "", fmt.Errorf("thread id is empty or not safe to put in a gateway path")
	}
	path := "/v0/inboxes/" + url.PathEscape(c.InboxID) + "/threads/" + url.PathEscape(threadID)
	body, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", "", "", err
	}
	return parseThreadBody(body)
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
		return nil, err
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
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("agentmail HTTP %d", resp.StatusCode)
	}
	return body, nil
}

func parseThreadBody(raw []byte) (subject, body, from string, err error) {
	var doc map[string]any
	if err = json.Unmarshal(raw, &doc); err != nil {
		return "", "", "", err
	}
	subject = asString(doc["subject"])
	from = firstSender(doc["senders"])
	if msgs, ok := doc["messages"].([]any); ok && len(msgs) > 0 {
		var b strings.Builder
		for _, item := range msgs {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			if subject == "" {
				subject = asString(m["subject"])
			}
			if from == "" {
				from = asString(m["from"])
			}
			text := firstNonEmpty(asString(m["extracted_text"]), asString(m["text"]), asString(m["preview"]))
			if text == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteString("\n\n")
			}
			b.WriteString(text)
		}
		body = b.String()
	}
	if body == "" {
		body = firstNonEmpty(asString(doc["preview"]), asString(doc["extracted_text"]), asString(doc["text"]))
	}
	return subject, body, from, nil
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func firstSender(v any) string {
	list, ok := v.([]any)
	if !ok || len(list) == 0 {
		return ""
	}
	s, _ := list[0].(string)
	return s
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
