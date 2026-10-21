// Package api implements shared presets and a durable, single-worker generation queue.
package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	_ "modernc.org/sqlite"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"
)

type Config struct {
	DataDir      string
	WorkerSocket string
	QueueLimit   int
	Now          func() time.Time
	KeyID        func(context.Context) string
}
type Server struct {
	cfg    Config
	db     *sql.DB
	mu     sync.Mutex
	client *http.Client
	wake   chan struct{}
}
type Character struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Description    string   `json:"description"`
	DefaultStyleID string   `json:"default_style_id"`
	References     []string `json:"-"`
}
type Style struct {
	ID          string `json:"id"`
	CharacterID string `json:"character_id"`
	Name        string `json:"name"`
	Caption     string `json:"caption"`
}

func Open(c Config) (*Server, error) {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.QueueLimit <= 0 {
		c.QueueLimit = 16
	}
	if c.KeyID == nil {
		c.KeyID = func(context.Context) string { return "" }
	}
	dir, e := filepath.Abs(c.DataDir)
	if e != nil {
		return nil, e
	}
	c.DataDir = dir
	for _, p := range []string{dir, filepath.Join(dir, "references"), filepath.Join(dir, "audio")} {
		if e = os.MkdirAll(p, 0700); e != nil {
			return nil, e
		}
	}
	db, e := sql.Open("sqlite", filepath.Join(dir, "api.sqlite"))
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	s := &Server{cfg: c, db: db, wake: make(chan struct{}, 1)}
	s.client = &http.Client{Timeout: 300 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", c.WorkerSocket)
	}}}
	_, e = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000; CREATE TABLE IF NOT EXISTS objects(kind TEXT,id TEXT PRIMARY KEY,data BLOB NOT NULL); CREATE TABLE IF NOT EXISTS jobs(id TEXT PRIMARY KEY,state TEXT NOT NULL,created TEXT NOT NULL,data BLOB NOT NULL); CREATE TABLE IF NOT EXISTS idem(scope TEXT,key TEXT,hash TEXT,job TEXT,expires TEXT,PRIMARY KEY(scope,key));`)
	if e != nil {
		db.Close()
		return nil, e
	}
	jobs, e := s.jobs()
	if e != nil {
		db.Close()
		return nil, e
	}
	for _, j := range jobs {
		if j.State == "running" {
			if err := os.Remove(s.audioPath(j.ID)); err != nil && !os.IsNotExist(err) {
				db.Close()
				return nil, err
			}
			j.State = "failed"
			j.ErrorCode = "interrupted"
			now := s.now()
			j.CompletedAt = &now
			end := now.Add(6 * time.Hour)
			j.ExpiresAt = &end
			if e = s.saveJob(j); e != nil {
				db.Close()
				return nil, e
			}
		}
	}
	if e = s.GC(); e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func (s *Server) Close() error   { s.client.CloseIdleConnections(); return s.db.Close() }
func (s *Server) now() time.Time { return s.cfg.Now().UTC() }
func id() string {
	var b [16]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b[:])
}
func (s *Server) put(kind, id string, v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = s.db.Exec("INSERT OR REPLACE INTO objects VALUES(?,?,?)", kind, id, b)
	return e
}
func (s *Server) get(kind, id string, v any) error {
	var b []byte
	e := s.db.QueryRow("SELECT data FROM objects WHERE kind=? AND id=?", kind, id).Scan(&b)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}
func (s *Server) objects(kind string) ([][]byte, error) {
	rows, e := s.db.Query("SELECT data FROM objects WHERE kind=? ORDER BY id", kind)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := [][]byte{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, code string) {
	reply(w, status, map[string]string{"code": code, "message": code})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		fail(w, 400, "invalid_json")
		return false
	}
	if e := d.Decode(new(any)); e != io.EOF {
		fail(w, 400, "invalid_json")
		return false
	}
	return true
}
func valid(s string, min, max int) bool {
	return utf8.ValidString(s) && utf8.RuneCountInString(s) >= min && utf8.RuneCountInString(s) <= max
}
func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /characters", s.characters)
	m.HandleFunc("POST /characters", s.createCharacter)
	m.HandleFunc("GET /characters/{id}", s.character)
	m.HandleFunc("PATCH /characters/{id}", s.patchCharacter)
	m.HandleFunc("DELETE /characters/{id}", s.deleteCharacter)
	m.HandleFunc("GET /characters/{id}/styles", s.styles)
	m.HandleFunc("POST /characters/{id}/styles", s.createStyle)
	m.HandleFunc("GET /characters/{id}/styles/{style}", s.style)
	m.HandleFunc("PATCH /characters/{id}/styles/{style}", s.patchStyle)
	m.HandleFunc("DELETE /characters/{id}/styles/{style}", s.deleteStyle)
	m.HandleFunc("POST /generations", s.createGeneration)
	m.HandleFunc("GET /generations", s.listGenerations)
	m.HandleFunc("GET /generations/{id}", s.generation)
	m.HandleFunc("GET /generations/{id}/audio", s.audio)
	m.HandleFunc("POST /generations/{id}/cancellations", s.cancel)
	return m
}
func (s *Server) characters(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	bs, e := s.objects("character")
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	out := []Character{}
	for _, b := range bs {
		var c Character
		_ = json.Unmarshal(b, &c)
		out = append(out, c)
	}
	reply(w, 200, out)
}

// Character reference paths are persisted separately from their public representation.
type storedCharacter struct {
	Character
	Paths []string `json:"paths"`
}

func (s *Server) loadCharacter(id string) (storedCharacter, error) {
	var c storedCharacter
	e := s.get("character", id, &c)
	return c, e
}
func (s *Server) character(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.loadCharacter(r.PathValue("id"))
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	reply(w, 200, c.Character)
}
func (s *Server) createCharacter(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Caption     string `json:"caption"`
		References  []struct {
			WAV string `json:"wav_base64"`
		} `json:"references"`
	}
	if !decode(w, r, &q) {
		return
	}
	if !valid(q.Name, 1, 100) || !valid(q.Description, 0, 2000) || !valid(q.Caption, 1, 2000) || len(q.References) < 1 || len(q.References) > 4 {
		fail(w, 422, "invalid_character")
		return
	}
	c := storedCharacter{Character: Character{ID: id(), Name: q.Name, Description: q.Description, DefaultStyleID: id()}, Paths: []string{}}
	total := 0
	seconds := 0.0
	for _, ref := range q.References {
		b, e := decodeWAV(ref.WAV)
		if e != nil {
			fail(w, 422, "invalid_reference")
			return
		}
		dur, _, _, e := wavInfo(b, true)
		if e != nil {
			fail(w, 422, "invalid_reference")
			return
		}
		total += len(b)
		seconds += dur
		if total > 16<<20 || seconds > 120 {
			fail(w, 422, "invalid_reference")
			return
		}
	}
	for _, ref := range q.References {
		b, _ := decodeWAV(ref.WAV)
		p := filepath.Join(s.cfg.DataDir, "references", id()+".wav")
		if e := os.WriteFile(p, b, 0600); e != nil {
			for _, p := range c.Paths {
				_ = os.Remove(p)
			}
			fail(w, 500, "storage_error")
			return
		}
		c.Paths = append(c.Paths, p)
	}
	var validation struct {
		TextTokens    *int `json:"text_tokens"`
		CaptionTokens *int `json:"caption_tokens"`
	}
	status, err := s.worker(r.Context(), "/validate", inference{Text: "確認。", Caption: q.Caption, Model: "small-mf", Steps: 8, Seed: 42, References: c.Paths}, &validation)
	if err != nil || validation.TextTokens == nil || validation.CaptionTokens == nil {
		for _, p := range c.Paths {
			_ = os.Remove(p)
		}
		if status != 422 {
			status = 503
		}
		fail(w, status, "worker_validation_failed")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e == nil {
		cb, _ := json.Marshal(c)
		st := Style{ID: c.DefaultStyleID, CharacterID: c.ID, Name: "default", Caption: q.Caption}
		sb, _ := json.Marshal(st)
		_, e = tx.Exec("INSERT INTO objects VALUES('character',?,?)", c.ID, cb)
		if e == nil {
			_, e = tx.Exec("INSERT INTO objects VALUES('style',?,?)", st.ID, sb)
		}
		if e == nil {
			e = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if e != nil {
		for _, p := range c.Paths {
			_ = os.Remove(p)
		}
		fail(w, 500, "storage_error")
		return
	}
	reply(w, 201, c.Character)
}
func (s *Server) patchCharacter(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name        *string `json:"name"`
		Description *string `json:"description"`
		Default     *string `json:"default_style_id"`
	}
	if !decode(w, r, &q) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.loadCharacter(r.PathValue("id"))
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	if q.Name != nil {
		if !valid(*q.Name, 1, 100) {
			fail(w, 422, "invalid_name")
			return
		}
		c.Name = *q.Name
	}
	if q.Description != nil {
		if !valid(*q.Description, 0, 2000) {
			fail(w, 422, "invalid_description")
			return
		}
		c.Description = *q.Description
	}
	if q.Default != nil {
		var st Style
		if s.get("style", *q.Default, &st) != nil || st.CharacterID != c.ID {
			fail(w, 422, "invalid_style")
			return
		}
		c.DefaultStyleID = *q.Default
	}
	if s.put("character", c.ID, c) != nil {
		fail(w, 500, "storage_error")
		return
	}
	reply(w, 200, c.Character)
}
func (s *Server) deleteCharacter(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, e := s.loadCharacter(r.PathValue("id"))
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	bs, e := s.objects("style")
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	tx, e := s.db.Begin()
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	defer tx.Rollback()
	_, e = tx.Exec("DELETE FROM objects WHERE id=?", c.ID)
	for _, b := range bs {
		var st Style
		_ = json.Unmarshal(b, &st)
		if st.CharacterID == c.ID && e == nil {
			_, e = tx.Exec("DELETE FROM objects WHERE id=?", st.ID)
		}
	}
	if e == nil {
		e = tx.Commit()
	}
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	w.WriteHeader(204)
}
func (s *Server) styles(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.loadCharacter(r.PathValue("id")); e != nil {
		fail(w, 404, "not_found")
		return
	}
	bs, e := s.objects("style")
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	out := []Style{}
	for _, b := range bs {
		var st Style
		_ = json.Unmarshal(b, &st)
		if st.CharacterID == r.PathValue("id") {
			out = append(out, st)
		}
	}
	reply(w, 200, out)
}
func (s *Server) findStyle(r *http.Request) (Style, error) {
	var st Style
	e := s.get("style", r.PathValue("style"), &st)
	if e == nil && st.CharacterID != r.PathValue("id") {
		e = sql.ErrNoRows
	}
	return st, e
}
func (s *Server) style(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, e := s.findStyle(r)
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	reply(w, 200, st)
}
func (s *Server) createStyle(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name    string `json:"name"`
		Caption string `json:"caption"`
	}
	if !decode(w, r, &q) {
		return
	}
	if !valid(q.Name, 1, 100) || !valid(q.Caption, 1, 2000) {
		fail(w, 422, "invalid_style")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.loadCharacter(r.PathValue("id")); e != nil {
		fail(w, 404, "not_found")
		return
	}
	st := Style{ID: id(), CharacterID: r.PathValue("id"), Name: q.Name, Caption: q.Caption}
	if s.put("style", st.ID, st) != nil {
		fail(w, 500, "storage_error")
		return
	}
	reply(w, 201, st)
}
func (s *Server) patchStyle(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Name    *string `json:"name"`
		Caption *string `json:"caption"`
	}
	if !decode(w, r, &q) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st, e := s.findStyle(r)
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	if q.Name != nil {
		if !valid(*q.Name, 1, 100) {
			fail(w, 422, "invalid_name")
			return
		}
		st.Name = *q.Name
	}
	if q.Caption != nil {
		if !valid(*q.Caption, 1, 2000) {
			fail(w, 422, "invalid_caption")
			return
		}
		st.Caption = *q.Caption
	}
	if s.put("style", st.ID, st) != nil {
		fail(w, 500, "storage_error")
		return
	}
	reply(w, 200, st)
}
func (s *Server) deleteStyle(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, e := s.findStyle(r)
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	c, e := s.loadCharacter(st.CharacterID)
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	if c.DefaultStyleID == st.ID {
		fail(w, 409, "default_style")
		return
	}
	if _, e = s.db.Exec("DELETE FROM objects WHERE id=?", st.ID); e != nil {
		fail(w, 500, "storage_error")
		return
	}
	w.WriteHeader(204)
}
