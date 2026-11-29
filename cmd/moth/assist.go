package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/Ackberry/moth/internal/forms"
	"github.com/Ackberry/moth/internal/packet"
)

// assistTECO runs on the reporter's computer so the same browser stays
// available for CAPTCHA, review, and submission.
func assistTECO(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: moth assist-teco FILE")
	}
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return fmt.Errorf("read the downloaded filing packet: %w", err)
	}
	var report packet.Packet
	if err := json.Unmarshal(raw, &report); err != nil {
		return fmt.Errorf("read filing packet JSON: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	input := bufio.NewReader(os.Stdin)
	session, err := forms.AssistTECO(ctx, report, func(ctx context.Context, message string) error {
		fmt.Fprintln(os.Stderr, message)
		fmt.Fprintln(os.Stderr, "Press Enter here when ready.")
		return waitForEnter(ctx, input)
	})
	if session != nil {
		defer session.Close()
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	if session == nil {
		return fmt.Errorf("start TECO assistance: %w. The copy-paste packet is available on the case page", err)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "TECO assistance stopped.", err)
		fmt.Fprintln(os.Stderr, "You can continue in the browser using the copy-paste packet on the case page.")
	} else {
		fmt.Fprintln(os.Stderr, "Review and edit the TECO form in the browser, then press Send there when ready.")
	}
	fmt.Fprintln(os.Stderr, "Close the form tab when finished.")
	<-session.HandOff()
	return nil
}

// waitForEnter also stops waiting when the reporter closes the form tab.
func waitForEnter(ctx context.Context, input *bufio.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	result := make(chan error, 1)
	go func() {
		_, err := input.ReadString('\n')
		result <- err
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-result:
		return err
	}
}
