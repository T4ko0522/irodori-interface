package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"time"
)

type inference struct {
	Text       string   `json:"text"`
	Caption    string   `json:"caption"`
	Model      string   `json:"model"`
	Steps      int      `json:"steps"`
	MaxSeconds int      `json:"max_seconds"`
	Seed       int64    `json:"seed"`
	References []string `json:"references"`
	OutputPath string   `json:"output_path,omitempty"`
}
type Job struct {
	ID            string     `json:"id"`
	State         string     `json:"state"`
	Text          string     `json:"text"`
	CharacterID   string     `json:"character_id"`
	CharacterName string     `json:"character_name"`
	StyleID       string     `json:"style_id"`
	StyleName     string     `json:"style_name"`
	Model         string     `json:"model"`
	Steps         int        `json:"steps"`
	MaxSeconds    int        `json:"max_seconds"`
	Seed          int64      `json:"seed"`
	KeyID         string     `json:"key_id"`
	CreatedAt     time.Time  `json:"created_at"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	ErrorCode     string     `json:"error_code,omitempty"`
	Downloadable  bool       `json:"downloadable"`
	AudioURL      string     `json:"audio_url,omitempty"`
	StatusURL     string     `json:"status_url"`
	Input         inference  `json:"-"`
}
type storedJob struct {
	Job
	Snapshot inference `json:"snapshot"`
}

func (s *Server) job(id string) (*Job, error) {
	var b []byte
	e := s.db.QueryRow("SELECT data FROM jobs WHERE id=?", id).Scan(&b)
	if e != nil {
		return nil, e
	}
	j := storedJob{Job: Job{MaxSeconds: 30}, Snapshot: inference{MaxSeconds: 30}}
	e = json.Unmarshal(b, &j)
	j.Input = j.Snapshot
	return &j.Job, e
}
func jobBytes(j *Job) []byte { b, _ := json.Marshal(storedJob{Job: *j, Snapshot: j.Input}); return b }
func (s *Server) saveJob(j *Job) error {
	_, e := s.db.Exec("INSERT OR REPLACE INTO jobs VALUES(?,?,?,?)", j.ID, j.State, j.CreatedAt.Format(time.RFC3339Nano), jobBytes(j))
	return e
}
func (s *Server) jobs() ([]*Job, error) {
	rows, e := s.db.Query("SELECT data FROM jobs ORDER BY created,id")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []*Job{}
	for rows.Next() {
		var b []byte
		if e = rows.Scan(&b); e != nil {
			return nil, e
		}
		j := storedJob{Job: Job{MaxSeconds: 30}, Snapshot: inference{MaxSeconds: 30}}
		if e = json.Unmarshal(b, &j); e != nil {
			return nil, e
		}
		j.Input = j.Snapshot
		out = append(out, &j.Job)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out, rows.Err()
}
func (s *Server) present(j *Job) Job {
	v := *j
	v.Downloadable = j.State == "succeeded" && j.ExpiresAt != nil && s.now().Before(*j.ExpiresAt)
	v.AudioURL = ""
	if v.Downloadable {
		v.AudioURL = "/generations/" + j.ID + "/audio"
	}
	v.StatusURL = "/generations/" + j.ID
	return v
}

type workerFailure struct{ code string }

func (e *workerFailure) Error() string { return e.code }

func workerErrorCode(err error, fallback string) string {
	var failure *workerFailure
	if errors.As(err, &failure) {
		return failure.code
	}
	return fallback
}

func (s *Server) worker(ctx context.Context, route string, in inference, out any) (int, error) {
	b, _ := json.Marshal(in)
	req, e := http.NewRequestWithContext(ctx, "POST", "http://worker"+route, bytes.NewReader(b))
	if e != nil {
		return 503, e
	}
	req.Header.Set("Content-Type", "application/json")
	resp, e := s.client.Do(req)
	if e != nil {
		return 503, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var failure struct {
			Code string `json:"code"`
		}
		decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
		if decoder.Decode(&failure) == nil && decoder.Decode(new(any)) == io.EOF {
			switch failure.Code {
			case "caption_token_limit", "text_token_limit", "invalid_normalized_text", "audio_duration_limit", "invalid_audio", "inference_failed":
				return resp.StatusCode, &workerFailure{code: failure.Code}
			}
		}
		return resp.StatusCode, errors.New("worker rejected input")
	}
	d := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if e = d.Decode(out); e != nil {
		return 503, e
	}
	return 200, nil
}
func (s *Server) createGeneration(w http.ResponseWriter, r *http.Request) {
	key := r.Header.Get("Idempotency-Key")
	if len(key) < 1 || len(key) > 128 {
		fail(w, 400, "invalid_idempotency_key")
		return
	}
	for _, b := range []byte(key) {
		if b < 33 || b > 126 {
			fail(w, 400, "invalid_idempotency_key")
			return
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	body, e := io.ReadAll(r.Body)
	if e != nil {
		fail(w, 400, "invalid_json")
		return
	}
	var q struct {
		Text        string `json:"text"`
		CharacterID string `json:"character_id"`
		StyleID     string `json:"style_id"`
		Model       string `json:"model"`
		Steps       *int   `json:"steps"`
		MaxSeconds  *int   `json:"max_seconds"`
		Seed        *int64 `json:"seed"`
	}
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "invalid_json")
		return
	}
	if !valid(q.Text, 1, 1000) {
		fail(w, 422, "invalid_text")
		return
	}
	if q.Model == "" {
		q.Model = "small-mf"
	}
	steps := 8
	if q.Model == "small" {
		steps = 40
	} else if q.Model != "small-mf" {
		fail(w, 422, "invalid_model")
		return
	}
	if q.Steps != nil {
		steps = *q.Steps
	}
	if (q.Model == "small" && steps != 40) || (q.Model == "small-mf" && steps != 4 && steps != 8 && steps != 16) {
		fail(w, 422, "invalid_steps")
		return
	}
	maxSeconds := 30
	if q.MaxSeconds != nil {
		maxSeconds = *q.MaxSeconds
	}
	if maxSeconds < 1 || maxSeconds > 120 {
		fail(w, 422, "invalid_max_seconds")
		return
	}
	seed := int64(0)
	if q.Seed == nil {
		var b [8]byte
		if _, e = rand.Read(b[:]); e != nil {
			fail(w, 500, "random_error")
			return
		}
		seed = int64(binary.LittleEndian.Uint64(b[:]) & 0x7fffffffffffffff)
	} else {
		seed = *q.Seed
		if seed < 0 {
			fail(w, 422, "invalid_seed")
			return
		}
	}
	hash := sha256.Sum256(body)
	digest := hex.EncodeToString(hash[:])
	scope := s.cfg.KeyID(r.Context())
	// Serialize acceptance with preset updates, idempotency and queue capacity checks.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.replay(w, scope, key, digest) {
		return
	}
	c, e := s.loadCharacter(q.CharacterID)
	if e != nil {
		fail(w, 422, "invalid_character")
		return
	}
	if q.StyleID == "" {
		q.StyleID = c.DefaultStyleID
	}
	var st Style
	if s.get("style", q.StyleID, &st) != nil || st.CharacterID != c.ID {
		fail(w, 422, "invalid_style")
		return
	}
	var count int
	if s.db.QueryRow("SELECT count(*) FROM jobs WHERE state='queued'").Scan(&count) != nil {
		fail(w, 500, "storage_error")
		return
	}
	if count >= s.cfg.QueueLimit {
		fail(w, 429, "queue_full")
		return
	}
	in := inference{Text: q.Text, Caption: st.Caption, Model: q.Model, Steps: steps, MaxSeconds: maxSeconds, Seed: seed, References: append([]string{}, c.Paths...)}
	var validation struct {
		TextTokens    *int `json:"text_tokens"`
		CaptionTokens *int `json:"caption_tokens"`
	}
	// Validation happens outside the metadata lock. Revalidate if references
	// changed before acceptance so jobs committed after a replacement use it.
	for {
		s.mu.Unlock()
		status, validationErr := s.worker(r.Context(), "/validate", in, &validation)
		s.mu.Lock()
		if s.replay(w, scope, key, digest) {
			return
		}
		if err := s.db.QueryRow("SELECT count(*) FROM jobs WHERE state='queued'").Scan(&count); err != nil {
			fail(w, 500, "storage_error")
			return
		}
		if count >= s.cfg.QueueLimit {
			fail(w, 429, "queue_full")
			return
		}
		if validationErr != nil {
			code := "worker_validation_failed"
			if status != 422 {
				status = 503
			} else {
				code = workerErrorCode(validationErr, code)
			}
			fail(w, status, code)
			return
		}
		if validation.TextTokens == nil || validation.CaptionTokens == nil || *validation.TextTokens < 1 || *validation.CaptionTokens < 1 {
			fail(w, 503, "invalid_worker_response")
			return
		}
		current, err := s.loadCharacter(c.ID)
		if err != nil {
			fail(w, 422, "invalid_character")
			return
		}
		if slices.Equal(current.Paths, in.References) {
			break
		}
		in.References = append([]string{}, current.Paths...)
		validation.TextTokens = nil
		validation.CaptionTokens = nil
	}
	now := s.now()
	j := &Job{ID: id(), State: "queued", Text: q.Text, CharacterID: c.ID, CharacterName: c.Name, StyleID: st.ID, StyleName: st.Name, Model: q.Model, Steps: steps, MaxSeconds: maxSeconds, Seed: seed, KeyID: scope, CreatedAt: now, Input: in}
	tx, e := s.db.Begin()
	if e == nil {
		_, e = tx.Exec("INSERT INTO jobs VALUES(?,?,?,?)", j.ID, j.State, now.Format(time.RFC3339Nano), jobBytes(j))
		if e == nil {
			_, e = tx.Exec("INSERT OR REPLACE INTO idem VALUES(?,?,?,?,?)", scope, key, digest, j.ID, now.Add(24*time.Hour).Format(time.RFC3339Nano))
		}
		if e == nil {
			e = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	w.Header().Set("Location", "/generations/"+j.ID)
	reply(w, 202, s.present(j))
}

// replay is called with the metadata mutex held.
func (s *Server) replay(w http.ResponseWriter, scope, key, digest string) bool {
	var oldHash, jobID, expires string
	e := s.db.QueryRow("SELECT hash,job,expires FROM idem WHERE scope=? AND key=?", scope, key).Scan(&oldHash, &jobID, &expires)
	if errors.Is(e, sql.ErrNoRows) {
		return false
	}
	if e != nil {
		fail(w, 500, "storage_error")
		return true
	}
	end, e := time.Parse(time.RFC3339Nano, expires)
	if e != nil {
		fail(w, 500, "storage_error")
		return true
	}
	if !s.now().Before(end) {
		return false
	}
	if oldHash != digest {
		fail(w, 409, "idempotency_conflict")
		return true
	}
	j, e := s.job(jobID)
	if errors.Is(e, sql.ErrNoRows) {
		fail(w, 410, "generation_expired")
		return true
	}
	if e != nil {
		fail(w, 500, "storage_error")
		return true
	}
	reply(w, 202, s.present(j))
	return true
}
func (s *Server) generation(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.job(r.PathValue("id"))
	if e != nil || !s.canReadJob(r, j) {
		fail(w, 404, "not_found")
		return
	}
	reply(w, 200, s.present(j))
}
func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 {
		var q struct{}
		if !decode(w, r, &q) {
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	j, e := s.job(r.PathValue("id"))
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	if j.State != "queued" {
		fail(w, 409, "not_queued")
		return
	}
	now := s.now()
	j.State = "cancelled"
	j.CompletedAt = &now
	end := now.Add(6 * time.Hour)
	j.ExpiresAt = &end
	if s.saveJob(j) != nil {
		fail(w, 500, "storage_error")
		return
	}
	reply(w, 200, s.present(j))
}
func (s *Server) audio(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	j, e := s.job(r.PathValue("id"))
	if e != nil || !s.canReadJob(r, j) {
		s.mu.Unlock()
		fail(w, 404, "not_found")
		return
	}
	if j.State != "succeeded" {
		s.mu.Unlock()
		fail(w, 409, "not_succeeded")
		return
	}
	if j.ExpiresAt == nil || !s.now().Before(*j.ExpiresAt) {
		s.mu.Unlock()
		fail(w, 410, "generation_expired")
		return
	}
	f, e := os.Open(s.audioPath(j.ID))
	s.mu.Unlock()
	if e != nil {
		fail(w, 404, "not_found")
		return
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeContent(w, r, j.ID+".wav", st.ModTime(), f)
}
func (s *Server) audioPath(id string) string { return filepath.Join(s.cfg.DataDir, "audio", id+".wav") }

type cursor struct {
	Completed time.Time `json:"completed"`
	ID        string    `json:"id"`
}

func (s *Server) listGenerations(w http.ResponseWriter, r *http.Request) {
	limit := 20
	var e error
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, e = strconv.Atoi(v)
		if e != nil || limit < 1 || limit > 100 {
			fail(w, 400, "invalid_limit")
			return
		}
	}
	var after *cursor
	if v := r.URL.Query().Get("cursor"); v != "" {
		b, e := base64.RawURLEncoding.DecodeString(v)
		var c cursor
		decoder := json.NewDecoder(bytes.NewReader(b))
		decoder.DisallowUnknownFields()
		if e != nil || decoder.Decode(&c) != nil || decoder.Decode(new(any)) != io.EOF || len(c.ID) != 32 || c.Completed.IsZero() {
			fail(w, 400, "invalid_cursor")
			return
		}
		if _, e := hex.DecodeString(c.ID); e != nil {
			fail(w, 400, "invalid_cursor")
			return
		}
		after = &c
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, e := s.jobs()
	if e != nil {
		fail(w, 500, "storage_error")
		return
	}
	all := []*Job{}
	for _, j := range jobs {
		if s.canReadJob(r, j) && j.State == "succeeded" && j.CompletedAt != nil {
			if _, e := os.Stat(s.audioPath(j.ID)); e == nil {
				all = append(all, j)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CompletedAt.Equal(*all[j].CompletedAt) {
			return all[i].ID > all[j].ID
		}
		return all[i].CompletedAt.After(*all[j].CompletedAt)
	})
	out := []Job{}
	next := ""
	for _, j := range all {
		if after != nil && (!j.CompletedAt.Before(after.Completed) && (!j.CompletedAt.Equal(after.Completed) || j.ID >= after.ID)) {
			continue
		}
		if len(out) == limit {
			last := out[len(out)-1]
			b, _ := json.Marshal(cursor{*last.CompletedAt, last.ID})
			next = base64.RawURLEncoding.EncodeToString(b)
			break
		}
		out = append(out, s.present(j))
	}
	reply(w, 200, struct {
		Items []Job  `json:"items"`
		Next  string `json:"next_cursor,omitempty"`
	}{out, next})
}
func (s *Server) Run(ctx context.Context) {
	gcCtx, stopGC := context.WithCancel(ctx)
	gcDone := make(chan struct{})
	go func() {
		defer close(gcDone)
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-gcCtx.Done():
				return
			case <-ticker.C:
				if err := s.GC(); err != nil {
					log.Print("api: garbage collection failure; will retry")
				}
			}
		}
	}()
	defer func() { stopGC(); <-gcDone }()
	for {
		if ctx.Err() != nil {
			return
		}
		worked, err := s.process(ctx)
		if err != nil {
			log.Print("api: queue storage failure; retrying")
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
	}
}
func (s *Server) process(ctx context.Context) (bool, error) {
	s.mu.Lock()
	jobs, e := s.jobs()
	if e != nil {
		s.mu.Unlock()
		return false, e
	}
	var j *Job
	for _, v := range jobs {
		if v.State == "queued" {
			j = v
			break
		}
	}
	if j == nil {
		s.mu.Unlock()
		return false, nil
	}
	j.State = "running"
	if err := s.saveJob(j); err != nil {
		s.mu.Unlock()
		return false, err
	}
	s.mu.Unlock()
	in := j.Input
	in.OutputPath = s.audioPath(j.ID)
	var out struct {
		SampleRate int `json:"sample_rate"`
		Frames     int `json:"frames"`
	}
	_, e = s.worker(ctx, "/synthesize", in, &out)
	if e == nil {
		var b []byte
		st, statErr := os.Lstat(in.OutputPath)
		if statErr != nil || !st.Mode().IsRegular() {
			e = errors.New("invalid output file")
		} else {
			b, e = os.ReadFile(in.OutputPath)
		}
		if e == nil {
			_, rate, frames, err := wavInfo(b)
			e = err
			if e == nil && (rate != out.SampleRate || frames != out.Frames) {
				e = errors.New("invalid output metadata")
			}
		}
	}
	now := s.now()
	j.CompletedAt = &now
	end := now.Add(6 * time.Hour)
	j.ExpiresAt = &end
	if e == nil {
		j.State = "succeeded"
	} else {
		j.State = "failed"
		j.ErrorCode = workerErrorCode(e, "synthesis_failed")
		_ = os.Remove(in.OutputPath)
	}
	reported := false
	for {
		s.mu.Lock()
		err := s.saveJob(j)
		s.mu.Unlock()
		if err == nil {
			return true, nil
		}
		if !reported {
			log.Print("api: completion storage failure; retrying")
			reported = true
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// GC removes files before records so a file failure remains retryable.
func (s *Server) GC() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	jobs, e := s.jobs()
	if e != nil {
		return e
	}
	var failures []error
	for _, j := range jobs {
		if j.ExpiresAt == nil || s.now().Before(*j.ExpiresAt) {
			continue
		}
		if e = os.Remove(s.audioPath(j.ID)); e != nil && !errors.Is(e, os.ErrNotExist) {
			failures = append(failures, e)
			continue
		}
		if _, e = s.db.Exec("DELETE FROM jobs WHERE id=?", j.ID); e != nil {
			failures = append(failures, e)
			continue
		}
	}
	e = s.gcIdempotency(s.now())
	if e != nil {
		failures = append(failures, e)
	}
	return errors.Join(failures...)
}

// gcIdempotency uses the same nanosecond precision as replay. SQLite's date
// functions round fractional seconds and can release a key before its deadline.
func (s *Server) gcIdempotency(now time.Time) error {
	rows, err := s.db.Query("SELECT scope,key,expires FROM idem")
	if err != nil {
		return err
	}
	type entry struct{ scope, key string }
	expired := []entry{}
	var failures []error
	for rows.Next() {
		var scope, key, rawExpiry string
		if err = rows.Scan(&scope, &key, &rawExpiry); err != nil {
			failures = append(failures, err)
			continue
		}
		expiry, parseErr := time.Parse(time.RFC3339Nano, rawExpiry)
		if parseErr != nil {
			failures = append(failures, errors.New("invalid idempotency expiry"))
			continue
		}
		if !now.Before(expiry) {
			expired = append(expired, entry{scope, key})
		}
	}
	if err = rows.Err(); err != nil {
		failures = append(failures, err)
	}
	if err = rows.Close(); err != nil {
		failures = append(failures, err)
	}
	for _, key := range expired {
		if _, err = s.db.Exec("DELETE FROM idem WHERE scope=? AND key=?", key.scope, key.key); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}
