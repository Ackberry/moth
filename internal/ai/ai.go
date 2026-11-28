package ai

import "context"

// Verdict is the fixed / not-fixed call on a pair of photos.
type Verdict struct {
	Label      string
	Confidence float64
	Reason     string
}

// Decider is the typed-decision side: mail class, pole-tag OCR, and the photo comparison.
// The live implementation is Jev. Tests and local runs use Mock.
type Decider interface {
	Classify(ctx context.Context, subject, body string) (string, error)
	ReadPoleTag(ctx context.Context, image []byte, format string) (string, error)
	ComparePhotos(ctx context.Context, before, after []byte, beforeFmt, afterFmt string) (Verdict, error)
}

// Drafter writes follow-up email bodies. The live implementation is Ollama Cloud.
type Drafter interface {
	Draft(ctx context.Context, prompt string) (string, error)
}
