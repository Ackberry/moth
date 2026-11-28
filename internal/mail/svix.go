package mail

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// ErrBadSignature is returned when an AgentMail webhook signature does not check out.
var ErrBadSignature = errors.New("webhook signature rejected")

// VerifySvix checks an AgentMail (Svix) signature over the raw body.
// secret is the whsec_ value from the AgentMail console. tolerance is how far
// svix-timestamp may drift; five minutes is the usual window.
func VerifySvix(secret, id, timestamp, signature string, body []byte, now time.Time, tolerance time.Duration) error {
	if secret == "" || id == "" || timestamp == "" || signature == "" {
		return ErrBadSignature
	}
	sec, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return ErrBadSignature
	}
	if tolerance <= 0 {
		tolerance = 5 * time.Minute
	}
	drift := now.Sub(time.Unix(sec, 0))
	if drift < 0 {
		drift = -drift
	}
	if drift > tolerance {
		return ErrBadSignature
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		key, err = base64.RawStdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
		if err != nil {
			return ErrBadSignature
		}
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id))
	mac.Write([]byte("."))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	for _, part := range strings.Fields(signature) {
		part = strings.TrimPrefix(part, "v1,")
		if hmac.Equal([]byte(part), []byte(want)) {
			return nil
		}
	}
	return ErrBadSignature
}
