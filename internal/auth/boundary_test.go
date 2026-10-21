package auth_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/T4ko0522/irodori-interface/internal/auth"
	"github.com/dunglas/httpsfv"
)

func independentlySignedRequest(t *testing.T, id string, private ed25519.PrivateKey, created, expires int64, nonce string) *http.Request {
	t.Helper()
	marshal := func(v httpsfv.StructuredFieldValue) string {
		t.Helper()
		value, err := httpsfv.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	r := httptest.NewRequest("GET", "https://tts.example.com/generations", nil)
	digest := sha256.Sum256(nil)
	d := httpsfv.NewDictionary()
	d.Add("sha-256", httpsfv.NewItem(digest[:]))
	r.Header.Set("Content-Digest", marshal(d))

	p := httpsfv.NewParams()
	p.Add("created", created)
	p.Add("expires", expires)
	p.Add("nonce", nonce)
	p.Add("keyid", id)
	p.Add("alg", "ed25519")
	il := httpsfv.InnerList{Params: p}
	for _, component := range []string{"@method", "@authority", "@path", "@query", "content-digest"} {
		il.Items = append(il.Items, httpsfv.NewItem(component))
	}
	input := httpsfv.NewDictionary()
	input.Add("sig1", il)
	inputValue := marshal(input)
	params := strings.TrimPrefix(inputValue, "sig1=")
	// This base is assembled in the test from the HTTP Message Signatures profile,
	// independently of auth.Sign and auth.signatureBase.
	base := strings.Join([]string{
		`"@method": GET`,
		`"@authority": tts.example.com`,
		`"@path": /generations`,
		`"@query": ?`,
		fmt.Sprintf(`"content-digest": %s`, r.Header.Get("Content-Digest")),
		`"@signature-params": ` + params,
	}, "\n")
	signature := ed25519.Sign(private, []byte(base))
	sd := httpsfv.NewDictionary()
	sd.Add("sig1", httpsfv.NewItem(signature))
	r.Header.Set("Signature-Input", inputValue)
	r.Header.Set("Signature", marshal(sd))
	return r
}

func TestSignatureTimeBoundariesAndIndependentRFC9421Base(t *testing.T) {
	baseNow := time.Unix(1800000000, 0).UTC()
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		createdOff int64
		expiresOff int64
		accepted   bool
	}{
		{name: "future limit inclusive", createdOff: 30, expiresOff: 300, accepted: true},
		{name: "future limit exceeded", createdOff: 31, expiresOff: 300},
		{name: "past limit within window", createdOff: -299, expiresOff: 1, accepted: true},
		{name: "past limit boundary but already expired", createdOff: -300, expiresOff: 0},
		{name: "past limit exceeded", createdOff: -301, expiresOff: 0},
		{name: "expires at now", createdOff: -10, expiresOff: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := baseNow
			a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "tts.example.com", func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if err := a.Add("key-a", "A", pub); err != nil {
				t.Fatal(err)
			}
			r := independentlySignedRequest(t, "key-a", private, now.Unix()+tc.createdOff, now.Unix()+tc.expiresOff, "nonce-boundary-000000000000")
			w := httptest.NewRecorder()
			a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, r)
			want := http.StatusUnauthorized
			if tc.accepted {
				want = http.StatusNoContent
			}
			if w.Code != want {
				t.Fatalf("status %d want %d", w.Code, want)
			}
		})
	}
}

func TestMultipleActiveKeysAndNonceReplayAfterReopen(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	path := filepath.Join(t.TempDir(), "auth.sqlite")
	a, err := auth.Open(path, "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	keys := make(map[string]ed25519.PrivateKey)
	for _, id := range []string{"key-a", "key-b"} {
		pub, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		keys[id] = private
		if err := a.Add(id, id, pub); err != nil {
			t.Fatal(err)
		}
	}
	serve := func(req *http.Request) int {
		w := httptest.NewRecorder()
		a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })).ServeHTTP(w, req)
		return w.Code
	}
	for _, id := range []string{"key-a", "key-b"} {
		req := independentlySignedRequest(t, id, keys[id], now.Unix(), now.Add(5*time.Minute).Unix(), "nonce-"+id+"-000000000000000")
		if got := serve(req); got != 204 {
			t.Fatalf("active key %s status %d", id, got)
		}
	}
	replay := independentlySignedRequest(t, "key-a", keys["key-a"], now.Unix(), now.Add(5*time.Minute).Unix(), "nonce-persisted-000000000000")
	if got := serve(replay); got != 204 {
		t.Fatalf("initial nonce status %d", got)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	a, err = auth.Open(path, "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := serve(replay); got != 401 {
		t.Fatalf("replayed nonce after reopen status %d", got)
	}
}
