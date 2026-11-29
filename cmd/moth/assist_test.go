package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAssistTECORejectsInvalidInput(t *testing.T) {
	if err := assistTECO(nil); err == nil || !strings.Contains(err.Error(), "usage:") {
		t.Fatalf("assist-teco without a file returned %v", err)
	}
	for _, tt := range []struct {
		name string
		data string
		want string
	}{
		{"invalid JSON", "report packet", "filing packet JSON"},
		{"unsupported agency", `{"agency":"tampa"}`, "requires a TECO packet"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			filename := filepath.Join(t.TempDir(), "downloaded filing packet.json")
			if err := os.WriteFile(filename, []byte(tt.data), 0600); err != nil {
				t.Fatal(err)
			}
			if err := assistTECO([]string{filename}); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("assist-teco returned %v, want %q", err, tt.want)
			}
		})
	}
}

func TestWaitForEnter(t *testing.T) {
	if err := waitForEnter(context.Background(), bufio.NewReader(strings.NewReader("\n"))); err != nil {
		t.Errorf("Enter returned %v", err)
	}
	if err := waitForEnter(context.Background(), bufio.NewReader(strings.NewReader(""))); !errors.Is(err, io.EOF) {
		t.Errorf("closed input returned %v, want EOF", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitForEnter(ctx, bufio.NewReader(strings.NewReader("\n"))); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled prompt returned %v, want context.Canceled", err)
	}
}
