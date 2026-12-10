package restorehub

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Webhook header names.
const (
	SignatureHeader = "X-RestoreHub-Signature"
	EventHeader     = "X-RestoreHub-Event"
	DeliveryHeader  = "X-RestoreHub-Delivery"
)

// DefaultWebhookTolerance is the maximum accepted age of a signature.
const DefaultWebhookTolerance = 5 * time.Minute

// ErrInvalidSignature is returned (wrapped) when a webhook signature does not verify.
var ErrInvalidSignature = errors.New("restorehub: invalid webhook signature")

// SignWebhook builds an X-RestoreHub-Signature value. Useful in tests.
func SignWebhook(payload []byte, secret string, t time.Time) string {
	ts := strconv.FormatInt(t.Unix(), 10)
	return "t=" + ts + ",v1=" + hmacHex(secret, ts, payload)
}

// VerifyWebhook checks header = "t=<unix>,v1=<hex HMAC-SHA256(secret, t + "." + payload)>"
// against the raw request body. tolerance <= 0 disables the timestamp check.
func VerifyWebhook(payload []byte, header, secret string, tolerance time.Duration) error {
	return verifyAt(payload, header, secret, tolerance, time.Now())
}

func verifyAt(payload []byte, header, secret string, tolerance time.Duration, now time.Time) error {
	var ts string
	var sigs []string
	for _, part := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	t, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || len(sigs) == 0 {
		return errors.Join(ErrInvalidSignature, errors.New("malformed header"))
	}
	if tolerance > 0 {
		age := now.Sub(time.Unix(t, 0))
		if age > tolerance || age < -tolerance {
			return errors.Join(ErrInvalidSignature, errors.New("timestamp outside tolerance"))
		}
	}
	want := hmacHex(secret, ts, payload)
	for _, s := range sigs {
		if hmac.Equal([]byte(want), []byte(s)) {
			return nil
		}
	}
	return errors.Join(ErrInvalidSignature, errors.New("signature mismatch"))
}

func hmacHex(secret, ts string, payload []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "."))
	m.Write(payload)
	return hex.EncodeToString(m.Sum(nil))
}

// WebhookMiddleware verifies the signature of every request before calling next.
// Invalid requests get 400. The body is buffered (max 1 MiB) and restored for next.
func WebhookMiddleware(secret string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "cannot read body", http.StatusBadRequest)
			return
		}
		if err := VerifyWebhook(body, r.Header.Get(SignatureHeader), secret, DefaultWebhookTolerance); err != nil {
			http.Error(w, "invalid signature", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}
