package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Ollama drafts text through the Sprites Ollama connector, native POST /api/chat.
type Ollama struct {
	Base  string
	Model string
	HTTP  *http.Client
}

func (o *Ollama) client() *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// Draft asks the configured cloud model for an email body. stream is false because the gateway buffers native chat.
func (o *Ollama) Draft(ctx context.Context, prompt string) (string, error) {
	if o.Base == "" {
		return "", fmt.Errorf("ollama base url is empty")
	}
	if o.Model == "" {
		return "", fmt.Errorf("OLLAMA_MODEL is empty")
	}
	payload, err := json.Marshal(map[string]any{
		"model":  o.Model,
		"stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": "You write short plain-text emails for a streetlight follow-up agent named Moth. No markdown, no subject line."},
			{"role": "user", "content": prompt},
		},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(o.Base, "/")+"/api/chat", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := o.client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("ollama HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", err
	}
	text := strings.TrimSpace(parsed.Message.Content)
	if text == "" {
		return "", fmt.Errorf("ollama returned an empty draft")
	}
	return text, nil
}
