package auth_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/T4ko0522/irodori-interface/internal/auth"
)

func TestSignedRequestsRejectTamperingReplayAndRevocation(t *testing.T) {
	now := time.Unix(1800000000, 0)
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err = a.Add("laptop", "Laptop", pub); err != nil {
		t.Fatal(err)
	}
	h := a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth.KeyID(r.Context()) != "laptop" {
			t.Error("missing caller")
		}
		w.WriteHeader(204)
	}))
	request := func(nonce string) *http.Request {
		r := httptest.NewRequest("POST", "https://tts.example.com/generations", bytes.NewBufferString(`{"text":"こんにちは"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "job1")
		if err := auth.Sign(r, []byte(`{"text":"こんにちは"}`), "laptop", priv, now, nonce); err != nil {
			t.Fatal(err)
		}
		return r
	}
	run := func(r *http.Request) int { w := httptest.NewRecorder(); h.ServeHTTP(w, r); return w.Code }
	if got := run(request("nonce-000000000000000001")); got != 204 {
		t.Fatalf("valid: %d", got)
	}
	if got := run(request("nonce-000000000000000001")); got != 401 {
		t.Fatalf("replay: %d", got)
	}
	for _, mutate := range []func(*http.Request){func(r *http.Request) { r.Method = "DELETE" }, func(r *http.Request) { r.URL.RawQuery = "limit=10" }, func(r *http.Request) { r.Header.Set("Idempotency-Key", "other") }, func(r *http.Request) { r.Body = http.NoBody }, func(r *http.Request) { r.Host = "evil.example" }, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }} {
		r := request("nonce-000000000000000002")
		mutate(r)
		if got := run(r); got != 401 {
			t.Fatalf("tampered: %d", got)
		}
	}
	r := request("nonce-000000000000000003")
	now = now.Add(5 * time.Minute)
	if got := run(r); got != 401 {
		t.Fatalf("expiry: %d", got)
	}
	r = request("nonce-000000000000000004")
	if err := a.Revoke("laptop"); err != nil {
		t.Fatal(err)
	}
	if got := run(r); got != 401 {
		t.Fatalf("revoked: %d", got)
	}
}

func TestConcurrentNonceHasOnlyOneWinner(t *testing.T) {
	now := time.Unix(1800000000, 0)
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := a.Add("pc", "PC", pub); err != nil {
		t.Fatal(err)
	}
	h := a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	var wg sync.WaitGroup
	results := make(chan int, 12)
	for range 12 {
		wg.Go(func() {
			r := httptest.NewRequest("GET", "https://tts.example.com/generations", nil)
			_ = auth.Sign(r, nil, "pc", priv, now, "same-nonce-000000000000")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			results <- w.Code
		})
	}
	wg.Wait()
	close(results)
	success := 0
	for code := range results {
		if code == 204 {
			success++
		} else if code != 401 {
			t.Errorf("status %d", code)
		}
	}
	if success != 1 {
		t.Fatalf("accepted %d", success)
	}
}

func TestEncodedGenerationPathProtectsIdempotencyKey(t *testing.T) {
	now := time.Unix(1800000000, 0)
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := a.Add("pc", "PC", pub); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "https://tts.example.com/%67enerations", bytes.NewBufferString(`{}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", "original")
	if err := auth.Sign(r, []byte(`{}`), "pc", priv, now, "encoded-path-000000000000"); err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Idempotency-Key", "tampered")
	w := httptest.NewRecorder()
	a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("tampered encoded path accepted: %d", w.Code)
	}
}
