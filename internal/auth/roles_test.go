package auth_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/T4ko0522/irodori-interface/internal/auth"
)

func TestKeyRolesAndLegacyMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, err = db.Exec(`CREATE TABLE keys(id TEXT PRIMARY KEY,name TEXT NOT NULL,public BLOB NOT NULL,revoked INTEGER NOT NULL DEFAULT 0); INSERT INTO keys VALUES(?,?,?,0)`, "legacy", "Legacy", []byte(pub))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	now := time.Unix(1800000000, 0)
	a, err := auth.Open(path, "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := a.AddWithRole("generator", "Generator", pub, auth.RoleGeneration); err != nil {
		t.Fatal(err)
	}
	if err := a.Add("default", "Default", pub); err != nil {
		t.Fatal(err)
	}
	if err := a.AddWithRole("bad", "Bad", pub, auth.Role("unknown")); err == nil {
		t.Fatal("accepted unknown role")
	}
	keys, err := a.Keys()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 3 || keys[0].Role != auth.RoleAdmin || keys[1].Role != auth.RoleGeneration || keys[2].Role != auth.RoleAdmin {
		t.Fatalf("roles: %+v", keys)
	}
	for _, tc := range []struct {
		id   string
		role auth.Role
	}{{"legacy", auth.RoleAdmin}, {"generator", auth.RoleGeneration}} {
		h := a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth.KeyID(r.Context()) != tc.id || auth.KeyRole(r.Context()) != tc.role {
				t.Errorf("wrong principal: %s %s", auth.KeyID(r.Context()), auth.KeyRole(r.Context()))
			}
			w.WriteHeader(204)
		}))
		r := httptest.NewRequest("GET", "https://tts.example.com/me", nil)
		if err := auth.Sign(r, nil, tc.id, priv, now, "nonce-000000000000000001"); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 204 {
			t.Fatalf("%s: %d", tc.id, w.Code)
		}
	}
}

func TestUnknownStoredRoleCannotAuthenticate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "auth.sqlite")
	now := time.Unix(1800000000, 0)
	a, err := auth.Open(path, "tts.example.com", func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if err := a.Add("unknown", "Unknown", pub); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE keys SET role='unexpected' WHERE id='unknown'"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	h := a.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unknown role reached handler")
		w.WriteHeader(204)
	}))
	r := httptest.NewRequest("GET", "https://tts.example.com/me", nil)
	if err := auth.Sign(r, nil, "unknown", priv, now, "nonce-000000000000000001"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("unknown role: %d", w.Code)
	}
}
