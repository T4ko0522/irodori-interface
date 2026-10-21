package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCORSPreflightAndAuthenticationErrors(t *testing.T) {
	a, err := Open(t.TempDir()+"/auth.sqlite", "api.example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	wrapped, err := CORS([]string{"https://web.example.com"}, a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, origin, method, headers string
		want                          int
		allowed                       bool
	}{
		{"allowed", "https://web.example.com", "PUT", "content-type,content-digest,signature-input,signature", 204, true},
		{"foreign", "https://other.example.com", "GET", "signature", 403, false},
		{"bad method", "https://web.example.com", "TRACE", "signature", 403, false},
		{"bad header", "https://web.example.com", "GET", "authorization", 403, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("OPTIONS", "http://api.example.com/characters", nil)
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Access-Control-Request-Method", tc.method)
			r.Header.Set("Access-Control-Request-Headers", tc.headers)
			w := httptest.NewRecorder()
			wrapped.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if got := w.Header().Get("Access-Control-Allow-Origin"); (got == tc.origin) != tc.allowed {
				t.Fatalf("allow origin: %q", got)
			}
		})
	}
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Add("browser", "Browser", pub); err != nil {
		t.Fatal(err)
	}
	for _, origin := range []string{"https://web.example.com", "https://other.example.com", ""} {
		signed := httptest.NewRequest("GET", "http://api.example.com/characters", nil)
		signed.Header.Set("Origin", origin)
		if err = Sign(signed, nil, "browser", private, time.Now(), "unique-nonce-for-"+origin+"-request"); err != nil {
			t.Fatal(err)
		}
		response := httptest.NewRecorder()
		wrapped.ServeHTTP(response, signed)
		if response.Code != 200 {
			t.Fatal(response.Code, response.Body.String())
		}
		if got := response.Header().Get("Access-Control-Allow-Origin"); (got != "") != (origin == "https://web.example.com") {
			t.Fatalf("unexpected CORS header %q for %q", got, origin)
		}
	}
	r := httptest.NewRequest("GET", "http://api.example.com/characters", nil)
	r.Header.Set("Origin", "https://web.example.com")
	w := httptest.NewRecorder()
	wrapped.ServeHTTP(w, r)
	if w.Code != 401 || w.Header().Get("Access-Control-Allow-Origin") != "https://web.example.com" || w.Header().Get("Vary") == "" {
		t.Fatalf("auth response: %d %v", w.Code, w.Header())
	}
}

func TestCORSRejectsInvalidConfiguration(t *testing.T) {
	for _, origin := range []string{"*", "null", "https://web.example.com/path", "https://user@web.example.com", "https://web.example.com?x=1"} {
		if _, err := CORS([]string{origin}, http.NotFoundHandler()); err == nil {
			t.Errorf("accepted %q", origin)
		}
	}
}
