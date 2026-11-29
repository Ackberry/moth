package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Ackberry/moth/internal/routing"
)

// Jev calls TypeSafe System One, POST /v1/systemone, through a Sprites gateway or directly.
type Jev struct {
	Base  string
	Key   string
	Model string
	HTTP  *http.Client
}

func (j *Jev) client() *http.Client {
	if j.HTTP != nil {
		return j.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (j *Jev) model() string {
	if j.Model != "" {
		return j.Model
	}
	return "jev-latest"
}

// Classify asks a choice question when keywords were not enough.
func (j *Jev) Classify(ctx context.Context, subject, body string) (string, error) {
	state := "Subject: " + subject + "\n\n" + body
	answers, err := j.ask(ctx, state, map[string]any{
		"kind": map[string]any{
			"type":         "choice",
			"instructions": "What kind of agency email about a streetlight repair is this?",
			"criteria": map[string]string{
				"confirmation": "The agency acknowledges the report or assigns a request number.",
				"update":       "A status change that is not a closure, such as scheduled or in progress.",
				"closed":       "The agency says the work is done or the ticket is closed.",
				"other":        "Unrelated or too unclear to file.",
			},
		},
	}, nil)
	if err != nil {
		return "", err
	}
	return answers["kind"].Choice, nil
}

// ReadPoleTag reads a short pole tag as a row of choice questions, which is what System One can return.
func (j *Jev) ReadPoleTag(ctx context.Context, image []byte, format string) (string, error) {
	format, err := imageFormat(format)
	if err != nil {
		return "", err
	}
	glyph := map[string]string{"blank": "No character at this position."}
	for _, r := range "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		glyph[string(r)] = "The character " + string(r) + "."
	}
	length := map[string]string{}
	for i := 0; i <= 10; i++ {
		length[fmt.Sprintf("%d", i)] = fmt.Sprintf("%d characters on the tag. Use 0 when no tag is readable.", i)
	}
	questions := map[string]any{
		"length": map[string]any{
			"type":         "choice",
			"instructions": "How many characters are on the pole identification tag in the photo? Choose 0 if there is no readable tag.",
			"criteria":     length,
		},
	}
	// The model can interpret a numeric position as one-based even when told to start at zero.
	for i, position := range [...]string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh", "eighth", "ninth", "tenth"} {
		questions[fmt.Sprintf("c%d", i)] = map[string]any{
			"type":         "choice",
			"instructions": fmt.Sprintf("Read the %s character of the pole tag, counting from the left. Choose blank if the tag does not have this position.", position),
			"criteria":     glyph,
		}
	}
	answers, err := j.ask(ctx, "Photo of a streetlight pole. Read the small ID painted or stuck on the pole. photo", questions, map[string]any{
		"photo": imageAsset(image, format),
	})
	if err != nil {
		return "", err
	}
	tag := poleTagFromAnswers(answers)
	if tag == "" {
		return "", nil
	}
	if routing.IsTECOGrid(tag) || routing.IsCityPoleID(tag) {
		return tag, nil
	}
	return "", nil
}

// ComparePhotos asks whether the lamp in the after photo is on.
func (j *Jev) ComparePhotos(ctx context.Context, before, after []byte, beforeFmt, afterFmt string) (Verdict, error) {
	bf, err := imageFormat(beforeFmt)
	if err != nil {
		return Verdict{}, err
	}
	af, err := imageFormat(afterFmt)
	if err != nil {
		return Verdict{}, err
	}
	answers, err := j.ask(ctx, "before is the earlier photo of a streetlight that was out. after is a new photo of the same pole.", map[string]any{
		"verdict": map[string]any{
			"type":         "choice",
			"instructions": "Looking at before and after, is the streetlight now lit?",
			"criteria": map[string]string{
				"fixed":     "The after photo shows the lamp illuminated, or the outage is visibly repaired.",
				"not_fixed": "The after photo still shows the lamp dark, missing, or unrepaired.",
			},
		},
	}, map[string]any{
		"before": imageAsset(before, bf),
		"after":  imageAsset(after, af),
	})
	if err != nil {
		return Verdict{}, err
	}
	a := answers["verdict"]
	label := a.Choice
	if label != "fixed" && label != "not_fixed" {
		return Verdict{}, fmt.Errorf("unexpected verdict %q", label)
	}
	conf := a.Confidence
	if conf <= 0 {
		conf = 0.5
	}
	return Verdict{Label: label, Confidence: conf, Reason: "jev choice"}, nil
}

type jevAnswer struct {
	Type       string  `json:"type"`
	Choice     string  `json:"choice"`
	Confidence float64 `json:"confidence"`
	Noul       float64 `json:"noul"`
}

func (j *Jev) ask(ctx context.Context, state string, questions map[string]any, assets map[string]any) (map[string]jevAnswer, error) {
	if j.Base == "" {
		return nil, fmt.Errorf("jev base url is empty")
	}
	payload := map[string]any{
		"model":     j.model(),
		"state":     state,
		"questions": questions,
	}
	if len(assets) > 0 {
		payload["assets"] = assets
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(j.Base, "/")+"/v1/systemone", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if len(assets) > 0 {
		req.Header.Set("TypeSafe-Danger-Zone-Images", "true")
	}
	if j.Key != "" && !strings.Contains(j.Base, "api.sprites.dev") {
		req.Header.Set("Authorization", "Bearer "+j.Key)
	}
	resp, err := j.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("jev HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Answers map[string]jevAnswer `json:"answers"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	if len(parsed.Answers) == 0 {
		return nil, fmt.Errorf("jev returned no answers")
	}
	return parsed.Answers, nil
}

func imageAsset(data []byte, format string) map[string]string {
	return map[string]string{
		"type":        "image",
		"format":      format,
		"data_base64": base64.StdEncoding.EncodeToString(data),
	}
}

func imageFormat(format string) (string, error) {
	switch strings.ToLower(strings.TrimPrefix(format, ".")) {
	case "jpg", "jpeg":
		return "jpeg", nil
	case "png":
		return "png", nil
	default:
		return "", fmt.Errorf("jev image reading accepts jpeg or png, not %q", format)
	}
}

func poleTagFromAnswers(answers map[string]jevAnswer) string {
	n := 0
	fmt.Sscan(answers["length"].Choice, &n)
	if n <= 0 {
		return ""
	}
	if n > 10 {
		n = 10
	}
	var b strings.Builder
	for i := 0; i < n; i++ {
		ch := answers[fmt.Sprintf("c%d", i)].Choice
		if ch == "" || ch == "blank" {
			break
		}
		if len(ch) != 1 {
			return ""
		}
		b.WriteString(ch)
	}
	return b.String()
}
