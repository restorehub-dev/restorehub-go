package restorehub

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVerifyWebhook(t *testing.T) {
	body := []byte(`{"id":"evt_1","type":"member.verified","data":{}}`)
	now := time.Now()
	h := SignWebhook(body, "whsec_x", now)
	if err := VerifyWebhook(body, h, "whsec_x", DefaultWebhookTolerance); err != nil {
		t.Fatal(err)
	}
	bad := []struct{ body, header, secret string }{
		{string(body) + " ", h, "whsec_x"},
		{string(body), h, "other"},
		{string(body), SignWebhook(body, "whsec_x", now.Add(-time.Hour)), "whsec_x"},
		{string(body), "", "whsec_x"},
		{string(body), "t=abc,v1=00", "whsec_x"},
	}
	for i, b := range bad {
		if err := VerifyWebhook([]byte(b.body), b.header, b.secret, DefaultWebhookTolerance); !errors.Is(err, ErrInvalidSignature) {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
}

func TestVerifyKnownVector(t *testing.T) {
	m := hmac.New(sha256.New, []byte("secret"))
	m.Write([]byte("1700000000.{}"))
	h := "t=1700000000,v1=" + hex.EncodeToString(m.Sum(nil))
	if err := verifyAt([]byte("{}"), h, "secret", time.Minute, time.Unix(1700000000, 0)); err != nil {
		t.Fatal(err)
	}
}

func TestWebhookMiddleware(t *testing.T) {
	var got string
	h := WebhookMiddleware("whsec_x", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
	}))
	body := `{"type":"member.verified"}`
	req := httptest.NewRequest("POST", "/hook", strings.NewReader(body))
	req.Header.Set(SignatureHeader, SignWebhook([]byte(body), "whsec_x", time.Now()))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 || got != body {
		t.Fatalf("code=%d got=%q", rec.Code, got)
	}
	req = httptest.NewRequest("POST", "/hook", strings.NewReader(body))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("unsigned code=%d", rec.Code)
	}
}
