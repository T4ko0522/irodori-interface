package auth_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/T4ko0522/irodori-interface/internal/auth"
)

// This invokes the browser's actual Web Crypto signer instead of duplicating its
// canonicalization in Go. Go-only installations may omit this integration seam.
func TestBrowserSignaturesAcceptedAndTamperingReplayRevocationRejected(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for the browser signer integration test")
	}
	now := time.Unix(1800000000, 0)
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "api.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Add("browser", "Browser", public); err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	privatePEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	handler := a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	sign := func(method, url, body, nonce string, idempotencyKey ...string) *http.Request {
		t.Helper()
		data := map[string]any{"private_pem": privatePEM, "key_id": "browser", "url": url, "method": method, "body": body, "now": now.Unix(), "nonce": nonce}
		if len(idempotencyKey) > 0 {
			data["idempotency_key"] = idempotencyKey[0]
		}
		input, _ := json.Marshal(data)
		cmd := exec.Command(node, "--experimental-strip-types", "../../web/scripts/sign-fixture.ts")
		cmd.Stdin = bytes.NewReader(input)
		output, err := cmd.Output()
		if err != nil {
			if failure, ok := err.(*exec.ExitError); ok {
				t.Fatalf("browser signer: %s", failure.Stderr)
			}
			t.Fatal(err)
		}
		var headers map[string]string
		if err = json.Unmarshal(output, &headers); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, url, bytes.NewBufferString(body))
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		return r
	}
	run := func(r *http.Request, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: status %d want %d", r.Method, r.URL, w.Code, want)
		}
	}
	url := "https://api.example.com/characters/a%2Fb/references?cursor=a%2Bb&limit=2"
	run(sign("GET", url, "", "browser-nonce-00000000001"), 204)
	run(sign("GET", url, "", "browser-nonce-00000000001"), 401)
	run(sign("PUT", "https://api.example.com/characters/test/references", `{"caption":"こんにちは。"}`, "browser-nonce-00000000002"), 204)
	changed := sign("PUT", "https://api.example.com/characters/test/references", `{"caption":"こんにちは。"}`, "browser-nonce-00000000003")
	changed.Method = "PATCH"
	run(changed, 401)
	changedBody := sign("PUT", "https://api.example.com/characters/test/references", `{"caption":"こんにちは。"}`, "browser-nonce-00000000005")
	changedBody.Body = io.NopCloser(strings.NewReader(`{"caption":"改ざん"}`))
	run(changedBody, 401)
	changedQuery := sign("GET", url, "", "browser-nonce-00000000006")
	changedQuery.URL.RawQuery = "limit=100"
	run(changedQuery, 401)
	run(sign("POST", "https://api.example.com/generations", `{"text":"こんにちは。","style_id":"style"}`, "browser-generation-0000001", "generation-request-1"), 204)
	changedKey := sign("POST", "https://api.example.com/generations", `{"text":"こんにちは。","style_id":"style"}`, "browser-generation-0000002", "generation-request-2")
	changedKey.Header.Set("Idempotency-Key", "tampered")
	run(changedKey, 401)
	revoked := sign("GET", url, "", "browser-nonce-00000000004")
	if err = a.Revoke("browser"); err != nil {
		t.Fatal(err)
	}
	run(revoked, 401)
}
