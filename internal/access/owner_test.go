package access

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestOwnerInviteAndSession(t *testing.T) {
	owner := Owner{Dir: t.TempDir()}
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	code, err := owner.Invite(now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Redeem(code, now.Add(7*24*time.Hour)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired invite: %v", err)
	}

	type result struct {
		token string
		err   error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			token, err := owner.Redeem(code, now)
			results <- result{token: token, err: err}
		}()
	}
	wg.Wait()
	close(results)
	var session string
	for res := range results {
		if errors.Is(res.err, ErrInvalid) {
			continue
		}
		if res.err != nil || session != "" {
			t.Fatalf("unexpected redemption result: %v", res.err)
		}
		session = res.token
	}
	if !owner.Valid(session, now) || owner.Valid(session, now.Add(SessionLifetime)) || owner.Valid(code, now) {
		t.Fatal("session lifetime or credential separation is incorrect")
	}
	if err := owner.SignOut(session); err != nil {
		t.Fatal(err)
	}
	if owner.Valid(session, now) {
		t.Fatal("signed-out session is still valid")
	}
	invite := func() string {
		t.Helper()
		code, err := owner.Invite(now)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	session, err = owner.Redeem(invite(), now)
	if err != nil {
		t.Fatal(err)
	}
	pending := invite()
	if err := owner.RevokeAll(); err != nil {
		t.Fatal(err)
	}
	if owner.Valid(session, now) {
		t.Fatal("revoked session is still valid")
	}
	if _, err := owner.Redeem(pending, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("revoked invite: %v", err)
	}
}
