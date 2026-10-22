// Package auth implements the application's strict RFC 9421 Ed25519 profile.
package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dunglas/httpsfv"
	_ "modernc.org/sqlite"

	"github.com/T4ko0522/irodori-interface/internal/limits"
)

const MaxBody = limits.RequestBodyBytes

var ErrUnauthorized = errors.New("invalid authentication")

type callerKey struct{}
type roleKey struct{}

type Role string

const (
	RoleAdmin      Role = "admin"
	RoleGeneration Role = "generation"
)

func (r Role) Valid() bool             { return r == RoleAdmin || r == RoleGeneration }
func KeyRole(ctx context.Context) Role { role, _ := ctx.Value(roleKey{}).(Role); return role }

func KeyID(ctx context.Context) string { s, _ := ctx.Value(callerKey{}).(string); return s }

type Key struct {
	ID      string `json:"id"`
	Role    Role   `json:"role"`
	Name    string `json:"name"`
	Revoked bool   `json:"revoked"`
}
type Authenticator struct {
	db        *sql.DB
	authority string
	now       func() time.Time
}

func Open(path, authority string, now func() time.Time) (*Authenticator, error) {
	if authority == "" || strings.ContainsAny(authority, "/\r\n ") {
		return nil, errors.New("authority must be a host with optional port")
	}
	if now == nil {
		now = time.Now
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000; CREATE TABLE IF NOT EXISTS keys(id TEXT PRIMARY KEY,name TEXT NOT NULL,public BLOB NOT NULL,revoked INTEGER NOT NULL DEFAULT 0); CREATE TABLE IF NOT EXISTS nonces(key_id TEXT NOT NULL,nonce TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(key_id,nonce));`)
	if err != nil {
		db.Close()
		return nil, err
	}
	// Upgrade databases created before key roles were introduced.
	rows, err := db.Query("PRAGMA table_info(keys)")
	if err != nil {
		db.Close()
		return nil, err
	}
	hasRole := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var defaultValue any
		if err = rows.Scan(&cid, &name, &kind, &notnull, &defaultValue, &pk); err != nil {
			break
		}
		if name == "role" {
			hasRole = true
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err == nil && !hasRole {
		_, err = db.Exec("ALTER TABLE keys ADD COLUMN role TEXT NOT NULL DEFAULT 'admin'")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Authenticator{db, authority, now}, nil
}
func (a *Authenticator) Close() error { return a.db.Close() }
func (a *Authenticator) Add(id, name string, pub ed25519.PublicKey) error {
	return a.AddWithRole(id, name, pub, RoleAdmin)
}
func (a *Authenticator) AddWithRole(id, name string, pub ed25519.PublicKey, role Role) error {
	if !role.Valid() {
		return errors.New("role must be admin or generation")
	}
	if !visible(id, 1, 100) || strings.ContainsAny(id, `"\`) || len(name) < 1 || len(name) > 100 || len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid key ID, name or Ed25519 public key")
	}
	_, err := a.db.Exec("INSERT INTO keys(id,name,public,role) VALUES(?,?,?,?)", id, name, []byte(pub), role)
	return err
}
func (a *Authenticator) Revoke(id string) error {
	r, err := a.db.Exec("UPDATE keys SET revoked=1 WHERE id=?", id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return errors.New("key not found")
	}
	return nil
}
func (a *Authenticator) Keys() ([]Key, error) {
	rows, err := a.db.Query("SELECT id,name,revoked,role FROM keys ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Key{}
	for rows.Next() {
		var k Key
		if err := rows.Scan(&k.ID, &k.Name, &k.Revoked, &k.Role); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}
func visible(s string, min, max int) bool {
	if len(s) < min || len(s) > max {
		return false
	}
	for _, c := range s {
		if c < 33 || c > 126 {
			return false
		}
	}
	return true
}
func components(r *http.Request, body []byte) []string {
	c := []string{"@method", "@authority", "@path", "@query", "content-digest"}
	if len(body) > 0 {
		c = append(c, "content-type")
	}
	if r.Method == "POST" && r.URL.Path == "/generations" {
		c = append(c, "idempotency-key")
	}
	return c
}
func signatureBase(r *http.Request, parts []string, params string) (string, error) {
	lines := make([]string, 0, len(parts)+1)
	for _, part := range parts {
		var v string
		switch part {
		case "@method":
			v = r.Method
		case "@authority":
			v = r.Host
		case "@path":
			v = r.URL.EscapedPath()
			if v == "" {
				v = "/"
			}
		case "@query":
			v = "?" + r.URL.RawQuery
		default:
			vs := r.Header.Values(part)
			if len(vs) != 1 {
				return "", ErrUnauthorized
			}
			v = strings.Trim(vs[0], " \t")
			if v == "" || strings.ContainsAny(v, "\r\n") {
				return "", ErrUnauthorized
			}
		}
		lines = append(lines, fmt.Sprintf("%q: %s", part, v))
	}
	lines = append(lines, `"@signature-params": `+params)
	return strings.Join(lines, "\n"), nil
}
func dictionary(name string, member httpsfv.Member) string {
	d := httpsfv.NewDictionary()
	d.Add(name, member)
	s, _ := httpsfv.Marshal(d)
	return s
}
func Sign(r *http.Request, body []byte, id string, private ed25519.PrivateKey, now time.Time, nonce string) error {
	if len(private) != ed25519.PrivateKeySize || !visible(nonce, 22, 128) {
		return errors.New("invalid key or nonce")
	}
	digest := sha256.Sum256(body)
	r.Header.Set("Content-Digest", dictionary("sha-256", httpsfv.NewItem(digest[:])))
	p := httpsfv.NewParams()
	p.Add("created", now.Unix())
	p.Add("expires", now.Add(5*time.Minute).Unix())
	p.Add("nonce", nonce)
	p.Add("keyid", id)
	p.Add("alg", "ed25519")
	parts := components(r, body)
	il := httpsfv.InnerList{Params: p}
	for _, s := range parts {
		il.Items = append(il.Items, httpsfv.NewItem(s))
	}
	input := dictionary("sig1", il)
	base, err := signatureBase(r, parts, strings.TrimPrefix(input, "sig1="))
	if err != nil {
		return err
	}
	r.Header.Set("Signature-Input", input)
	r.Header.Set("Signature", dictionary("sig1", httpsfv.NewItem(ed25519.Sign(private, []byte(base)))))
	return nil
}

// parseCanonical intentionally accepts only our documented canonical SF encoding.
// Re-serialization rejects duplicate dictionary members/parameters and ambiguous encodings.
func parseCanonical(h http.Header, name string) (*httpsfv.Dictionary, error) {
	v := h.Values(name)
	if len(v) != 1 || len(v[0]) > 4096 {
		return nil, ErrUnauthorized
	}
	d, err := httpsfv.UnmarshalDictionary(v)
	if err != nil {
		return nil, ErrUnauthorized
	}
	canonical, err := httpsfv.Marshal(d)
	if err != nil || canonical != v[0] || len(d.Names()) != 1 {
		return nil, ErrUnauthorized
	}
	return d, nil
}
func (a *Authenticator) verify(r *http.Request, body []byte) (string, error) {
	if r.Host != a.authority {
		return "", ErrUnauthorized
	}
	d, err := parseCanonical(r.Header, "Signature-Input")
	if err != nil {
		return "", err
	}
	m, ok := d.Get("sig1")
	if !ok {
		return "", ErrUnauthorized
	}
	il, ok := m.(httpsfv.InnerList)
	if !ok || len(il.Params.Names()) != 5 {
		return "", ErrUnauthorized
	}
	expected := components(r, body)
	if len(il.Items) != len(expected) {
		return "", ErrUnauthorized
	}
	for i, it := range il.Items {
		if it.Value != expected[i] || len(it.Params.Names()) != 0 {
			return "", ErrUnauthorized
		}
	}
	cr, _ := il.Params.Get("created")
	ex, _ := il.Params.Get("expires")
	nv, _ := il.Params.Get("nonce")
	kv, _ := il.Params.Get("keyid")
	av, _ := il.Params.Get("alg")
	created, cok := cr.(int64)
	expires, eok := ex.(int64)
	nonce, nok := nv.(string)
	id, iok := kv.(string)
	now := a.now().Unix()
	if !cok || !eok || !nok || !iok || av != "ed25519" || !visible(nonce, 22, 128) || !visible(id, 1, 100) || created > now+30 || expires <= now || created < now-300 || expires <= created || expires-created > 300 {
		return "", ErrUnauthorized
	}
	digest := sha256.Sum256(body)
	want := dictionary("sha-256", httpsfv.NewItem(digest[:]))
	if len(r.Header.Values("Content-Digest")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("Content-Digest")), []byte(want)) != 1 {
		return "", ErrUnauthorized
	}
	sd, err := parseCanonical(r.Header, "Signature")
	if err != nil {
		return "", err
	}
	sm, ok := sd.Get("sig1")
	if !ok {
		return "", ErrUnauthorized
	}
	si, ok := sm.(httpsfv.Item)
	if !ok || len(si.Params.Names()) != 0 {
		return "", ErrUnauthorized
	}
	sig, ok := si.Value.([]byte)
	if !ok {
		return "", ErrUnauthorized
	}
	var public []byte
	if err := a.db.QueryRow("SELECT public FROM keys WHERE id=? AND revoked=0", id).Scan(&public); err != nil || len(public) != ed25519.PublicKeySize {
		return "", ErrUnauthorized
	}
	input, _ := httpsfv.Marshal(d)
	base, err := signatureBase(r, expected, strings.TrimPrefix(input, "sig1="))
	if err != nil || !ed25519.Verify(public, []byte(base), sig) {
		return "", ErrUnauthorized
	}
	// Consume once only, while rechecking revocation in the same SQL statement.
	if _, err := a.db.Exec("DELETE FROM nonces WHERE expires<=?", now); err != nil {
		return "", err
	}
	res, err := a.db.Exec("INSERT INTO nonces(key_id,nonce,expires) SELECT ?,?,? WHERE EXISTS(SELECT 1 FROM keys WHERE id=? AND revoked=0)", id, nonce, expires, id)
	if err != nil {
		return "", ErrUnauthorized
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return "", ErrUnauthorized
	}
	return id, nil
}
func (a *Authenticator) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "body_too_large", "message": fmt.Sprintf("request body exceeds %d bytes", MaxBody)})
			return
		}
		id, err := a.verify(r, body)
		var role Role
		if err == nil {
			err = a.db.QueryRow("SELECT role FROM keys WHERE id=? AND revoked=0", id).Scan(&role)
			if !role.Valid() {
				err = ErrUnauthorized
			}
		}
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(401)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "unauthorized", "message": "valid request signature required"})
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		ctx := context.WithValue(r.Context(), callerKey{}, id)
		ctx = context.WithValue(ctx, roleKey{}, role)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
