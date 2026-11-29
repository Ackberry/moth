// Package forms runs assisted filing in a browser the reporter can operate.
package forms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

const browserTimeout = 10 * time.Second

var errHandoff = errors.New("the reporter has control of the form")

// Session owns a single browser tab. The adapter calls its methods in order
// from one goroutine while the reporter can interact with the browser directly.
type Session struct {
	ctx       context.Context
	close     func()
	origin    string
	handedOff bool
}

// Open opens a visible Chrome or Chromium window with a temporary profile.
// Close releases the browser and its profile when the reporter is done.
func Open(ctx context.Context, formURL string) (*Session, error) {
	return open(ctx, formURL, false)
}

func open(ctx context.Context, formURL string, headless bool) (*Session, error) {
	pageURL, err := url.Parse(formURL)
	if err != nil || pageURL.Host == "" || (pageURL.Scheme != "http" && pageURL.Scheme != "https") {
		return nil, errors.New("expected an HTTP or HTTPS form URL")
	}
	allocator, cancelAllocator := chromedp.NewExecAllocator(ctx,
		chromedp.Flag("headless", headless),
		chromedp.Flag("enable-automation", true),
		chromedp.Flag("no-first-run", true),
		chromedp.Flag("no-default-browser-check", true),
		chromedp.Flag("no-sandbox", false),
		chromedp.WSURLReadTimeout(browserTimeout),
	)
	lifetime, cancelLifetime := context.WithCancel(allocator)
	tab, cancelTab := chromedp.NewContext(lifetime)
	closeSession := func() {
		cancelLifetime()
		cancelTab()
		cancelAllocator()
	}
	if err := chromedp.Run(tab); err != nil {
		closeSession()
		return nil, fmt.Errorf("start Chrome or Chromium: %w", err)
	}

	tabID := chromedp.FromContext(tab).Target.TargetID
	chromedp.ListenBrowser(tab, func(event any) {
		if destroyed, ok := event.(*target.EventTargetDestroyed); ok && destroyed.TargetID == tabID {
			cancelLifetime()
		}
	})

	loadCtx, cancelLoad := context.WithTimeout(tab, browserTimeout)
	defer cancelLoad()
	// Form assistance needs the DOM and leaves network activity to the browser.
	if err := chromedp.Run(loadCtx, network.Disable(), chromedp.Navigate(formURL)); err != nil {
		closeSession()
		return nil, fmt.Errorf("open the form: %w", err)
	}
	return &Session{ctx: tab, close: closeSession, origin: pageURL.Scheme + "://" + pageURL.Host}, nil
}

// Fill puts a value into a blank, visible text control without simulating Enter.
// A value already entered by the reporter is preserved.
func (s *Session) Fill(selector, value string) error {
	return s.apply("fill", `([selector, value]) => {
		const matches = document.querySelectorAll(selector);
		if (matches.length !== 1) return false;
		const field = matches[0];
		const textInput = field instanceof HTMLInputElement &&
			["text", "email", "tel", "search", "url", "number"].includes(field.type);
		const textArea = field instanceof HTMLTextAreaElement;
		if ((!textInput && !textArea) || !field.checkVisibility({visibilityProperty: true}) ||
			field.matches(":disabled") || field.readOnly) return false;
		if (field.value === "") {
			if (field.maxLength >= 0 && value.length > field.maxLength) return false;
			const prototype = textInput ? HTMLInputElement.prototype : HTMLTextAreaElement.prototype;
			Object.getOwnPropertyDescriptor(prototype, "value").set.call(field, value);
			field.dispatchEvent(new Event("input", {bubbles: true}));
			field.dispatchEvent(new Event("change", {bubbles: true}));
		}
		return true;
	}`, selector, value)
}

// Advance clicks an adapter-selected intermediate button with type="button".
// This excludes native submit controls, including buttons whose type defaults to submit.
func (s *Session) Advance(selector string) error {
	return s.apply("advance using", `([selector]) => {
		const matches = document.querySelectorAll(selector);
		if (matches.length !== 1) return false;
		const button = matches[0];
		if (!(button instanceof HTMLButtonElement) || button.type !== "button" ||
			!button.checkVisibility({visibilityProperty: true}) || button.matches(":disabled")) return false;
		button.click();
		return true;
	}`, selector)
}

// Pause waits for the reporter to finish an action before the adapter resumes.
// The callback receives a context that ends when the form tab closes.
func (s *Session) Pause(confirm func(context.Context) error) error {
	if s.handedOff {
		return errHandoff
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if err := confirm(s.ctx); err != nil {
		return err
	}
	return s.ctx.Err()
}

// HandOff ends assistance and leaves the form open for editing and submission.
// The returned channel closes when the reporter closes the tab or the session ends.
func (s *Session) HandOff() <-chan struct{} {
	s.handedOff = true
	return s.ctx.Done()
}

// Close releases the browser after the reporter is done or cancels.
func (s *Session) Close() {
	s.close()
}

// apply checks and acts in one browser call so selectors cannot resolve to a
// different element between validation and the action.
func (s *Session) apply(action, script string, args ...string) error {
	var applied bool
	if err := s.evaluate(script, &applied, args...); err != nil {
		return fmt.Errorf("%s %q: %w", action, args[0], err)
	}
	if !applied {
		return fmt.Errorf("%s %q: expected one available control of the configured type", action, args[0])
	}
	return nil
}

// evaluate checks the origin inside the same browser call as the operation
// because the reporter or the page can navigate while assistance is paused.
func (s *Session) evaluate(script string, result any, args ...string) error {
	if s.handedOff {
		return errHandoff
	}
	encoded, err := json.Marshal(append([]string{s.origin}, args...))
	if err != nil {
		return fmt.Errorf("encode form action arguments: %w", err)
	}
	ctx, cancel := context.WithTimeout(s.ctx, browserTimeout)
	defer cancel()

	expression := `(([origin, ...args]) => {
		if (location.origin !== origin) throw new Error("the browser left the expected form site");
		return (` + script + `)(args);
	})(` + string(encoded) + `)`
	return chromedp.Run(ctx, chromedp.Evaluate(expression, result))
}
