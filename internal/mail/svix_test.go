package mail

import (
	"testing"
	"time"
)

func TestVerifySvixVector(t *testing.T) {
	// Independent HMAC vector: key is the bytes "moth-test-secret",
	// signed payload is msg_1.1700000000.{body}.
	secret := "whsec_bW90aC10ZXN0LXNlY3JldA=="
	body := []byte(`{"event_type":"message.received","event_id":"evt_1"}`)
	sig := "v1,ZgxCTLq9yui9oQ251fnZUCVH6UvkhjfzYqQLQvp09zs="
	now := time.Unix(1700000000, 0)
	if err := VerifySvix(secret, "msg_1", "1700000000", sig, body, now, 5*time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := VerifySvix(secret, "msg_1", "1700000000", "v1,bm90LXRoZS1zaWc=", body, now, 5*time.Minute); err == nil {
		t.Fatal("accepted a bad signature")
	}
	later := now.Add(10 * time.Minute)
	if err := VerifySvix(secret, "msg_1", "1700000000", sig, body, later, 5*time.Minute); err == nil {
		t.Fatal("accepted a stale timestamp")
	}
}
