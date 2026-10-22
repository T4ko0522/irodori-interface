package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/T4ko0522/irodori-interface/internal/auth"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestSignedGenerationKeyPermissions(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "tts.example.com", h.cfg.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	for _, v := range []struct {
		id   string
		role auth.Role
	}{{"admin", auth.RoleAdmin}, {"one", auth.RoleGeneration}, {"two", auth.RoleGeneration}} {
		if err := a.AddWithRole(v.id, v.id, pub, v.role); err != nil {
			t.Fatal(err)
		}
	}
	h.s.cfg.KeyID = auth.KeyID
	h.s.cfg.Role = auth.KeyRole
	handler := a.Wrap(h.s.Handler())
	nonce := 0
	request := func(key, method, path string, body any, status int) map[string]any {
		t.Helper()
		nonce++
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		r := httptest.NewRequest(method, "https://tts.example.com"+path, bytes.NewReader(b))
		if len(b) > 0 {
			r.Header.Set("Content-Type", "application/json")
		}
		if method == "POST" && path == "/generations" {
			r.Header.Set("Idempotency-Key", fmt.Sprint(nonce))
		}
		if err := auth.Sign(r, b, key, priv, h.cfg.Now(), fmt.Sprintf("nonce-%024d", nonce)); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s %s: %d want %d: %s", key, method, path, w.Code, status, w.Body.String())
		}
		out := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	for _, key := range []string{"admin", "one"} {
		me := request(key, "GET", "/me", nil, 200)
		wantRole := "generation"
		if key == "admin" {
			wantRole = "admin"
		}
		if me["key_id"] != key || me["role"] != wantRole {
			t.Fatal(me)
		}
	}
	base := "/characters/" + c.ID
	for _, path := range []string{"/characters", base, base + "/styles", base + "/styles/" + c.DefaultStyleID} {
		request("one", "GET", path, nil, 200)
	}
	for _, tc := range []struct{ method, path string }{
		{"POST", "/characters"}, {"PATCH", base}, {"DELETE", base},
		{"GET", base + "/references"}, {"PUT", base + "/references"}, {"POST", base + "/references"},
		{"DELETE", base + "/references/ref"}, {"PATCH", base + "/references/ref"}, {"GET", base + "/references/ref/audio"},
		{"POST", base + "/styles"}, {"PATCH", base + "/styles/" + c.DefaultStyleID}, {"DELETE", base + "/styles/" + c.DefaultStyleID},
	} {
		request("one", tc.method, tc.path, nil, 403)
	}
	request("admin", "POST", base+"/references", referenceBody(), 201)
	ids := []string{}
	for _, key := range []string{"one", "two", "one", "two", "one"} {
		j := request(key, "POST", "/generations", map[string]any{"character_id": c.ID, "text": "test"}, 202)
		if j["key_id"] != key {
			t.Fatal(j)
		}
		jid := j["id"].(string)
		ids = append(ids, jid)
		request(key, "POST", "/generations/"+jid+"/cancellations", nil, 403)
		if worked, err := h.s.process(t.Context()); err != nil || !worked {
			t.Fatalf("process: %v %v", worked, err)
		}
	}
	request("one", "GET", "/generations/"+ids[0], nil, 200)
	request("one", "GET", "/generations/"+ids[0]+"/audio", nil, 200)
	for _, path := range []string{"/generations/" + ids[1], "/generations/" + ids[1] + "/audio"} {
		request("one", "GET", path, nil, 404)
		request("admin", "GET", path, nil, 200)
	}
	all := request("admin", "GET", "/generations", nil, 200)["items"].([]any)
	if len(all) != 5 {
		t.Fatal(all)
	}
	for _, item := range all {
		if item.(map[string]any)["key_id"] == "" {
			t.Fatal(item)
		}
	}
	first := request("one", "GET", "/generations?limit=2", nil, 200)
	second := request("one", "GET", "/generations?limit=2&cursor="+first["next_cursor"].(string), nil, 200)
	if len(first["items"].([]any)) != 2 || len(second["items"].([]any)) != 1 || second["next_cursor"] != nil {
		t.Fatal(first, second)
	}
	seen := map[string]bool{}
	for _, page := range []map[string]any{first, second} {
		for _, v := range page["items"].([]any) {
			j := v.(map[string]any)
			jid := j["id"].(string)
			if j["key_id"] != "one" || seen[jid] {
				t.Fatal(j)
			}
			seen[jid] = true
		}
	}
}

func TestMissingGenerationOwnerAndUnknownRoleAreForbidden(t *testing.T) {
	for _, role := range []auth.Role{auth.RoleGeneration, auth.Role("unknown"), auth.Role("")} {
		t.Run(string(role), func(t *testing.T) {
			s, err := Open(Config{DataDir: t.TempDir(), Role: func(context.Context) auth.Role { return role }})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			for _, path := range []string{"/me", "/characters", "/generations"} {
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, httptest.NewRequest("GET", path, nil))
				if w.Code != 403 {
					t.Fatalf("%s: %d", path, w.Code)
				}
			}
		})
	}
}
