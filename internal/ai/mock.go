package ai

import (
	"context"

	"github.com/Ackberry/moth/internal/draft"
)

// Mock is the local stand-in for Jev and Ollama. It does not call the network.
type Mock struct {
	// Class, if set, is returned by Classify. Otherwise the caller should use keywords first.
	Class string
	// Tag is the pole id ReadPoleTag returns. Empty means "no tag visible".
	Tag string
	// Forced, if Label is set, is the photo verdict. Otherwise the size rule below is used.
	Forced Verdict
}

// Classify returns Class, or "other" when it is unset.
func (m Mock) Classify(context.Context, string, string) (string, error) {
	if m.Class == "" {
		return "other", nil
	}
	return m.Class, nil
}

// ReadPoleTag returns the configured tag. It does not look at the image.
func (m Mock) ReadPoleTag(context.Context, []byte, string) (string, error) {
	return m.Tag, nil
}

// ComparePhotos returns Forced, or a deterministic stand-in: a larger after-photo is "fixed".
func (m Mock) ComparePhotos(_ context.Context, before, after []byte, _, _ string) (Verdict, error) {
	if m.Forced.Label != "" {
		return m.Forced, nil
	}
	if len(after) > len(before) {
		return Verdict{Label: "fixed", Confidence: 0.9, Reason: "mock: the new photo is larger than the original"}, nil
	}
	return Verdict{Label: "not_fixed", Confidence: 0.8, Reason: "mock: the new photo is not larger than the original"}, nil
}

// Draft turns the prompt's KIND block into the same template the engine uses as a fallback.
func (Mock) Draft(_ context.Context, prompt string) (string, error) {
	return draft.Compose(draft.Parse(prompt)), nil
}
