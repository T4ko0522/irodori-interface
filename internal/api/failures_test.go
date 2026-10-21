package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type failureHarness struct {
	s               *Server
	cfg             Config
	mu              sync.Mutex
	mode            string
	worker          *http.Server
	now             time.Time
	cancelObserved  chan struct{}
	validateEntered chan struct{}
}

func newFailureHarness(t *testing.T) *failureHarness {
	t.Helper()
	h := &failureHarness{}
	h.cancelObserved = make(chan struct{})
	h.validateEntered = make(chan struct{})
	dir, err := os.MkdirTemp("/tmp", "irodori-fail-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "worker.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	h.worker = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		mode := h.mode
		h.mu.Unlock()
		if r.URL.Path == "/validate" {
			switch mode {
			case "validate-hang":
				_, _ = io.Copy(io.Discard, r.Body)
				close(h.validateEntered)
				<-r.Context().Done()
				close(h.cancelObserved)
				return
			case "validate-422":
				w.WriteHeader(422)
				return
			case "validate-503":
				w.WriteHeader(503)
				return
			case "validate-json":
				w.WriteHeader(200)
				_, _ = w.Write([]byte("{"))
				return
			case "validate-disconnect":
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = conn.Close()
				}
				return
			}
			_, _ = w.Write([]byte(`{"text_tokens":3,"caption_tokens":3}`))
			return
		}
		if mode == "synth-failure" {
			w.WriteHeader(500)
			return
		}
		var in inference
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(400)
			return
		}
		wav := testWAV()
		metadata := `{"sample_rate":8000,"frames":8000}`
		switch mode {
		case "synth-invalid-wav":
			wav = []byte("broken")
		case "synth-invalid-metadata":
			metadata = `{"sample_rate":16000,"frames":8000}`
		}
		if err := os.WriteFile(in.OutputPath, wav, 0600); err != nil {
			w.WriteHeader(500)
			return
		}
		_, _ = w.Write([]byte(metadata))
	})}
	go func() { _ = h.worker.Serve(ln) }()
	t.Cleanup(func() { _ = h.worker.Close() })
	h.now = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h.cfg = Config{DataDir: t.TempDir(), WorkerSocket: socket, QueueLimit: 16, Now: func() time.Time { return h.now }}
	h.s, err = Open(h.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.s.Close() })
	return h
}

func (h *failureHarness) setMode(mode string) {
	h.mu.Lock()
	h.mode = mode
	h.mu.Unlock()
}

func (h *failureHarness) raw(method, path, body, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, r)
	return w
}

func (h *failureHarness) createCharacter(t *testing.T) Character {
	t.Helper()
	ref := base64.StdEncoding.EncodeToString(testWAV())
	body, _ := json.Marshal(map[string]any{"name": "character", "caption": "caption", "references": []any{map[string]string{"wav_base64": ref}}})
	w := h.raw("POST", "/characters", string(body), "")
	if w.Code != 201 {
		t.Fatalf("create character status %d: %s", w.Code, w.Body.String())
	}
	var c Character
	if err := json.Unmarshal(w.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func (h *failureHarness) enqueue(t *testing.T, c Character, key string) Job {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"character_id": c.ID, "text": "あ", "seed": 42})
	w := h.raw("POST", "/generations", string(body), key)
	if w.Code != 202 {
		t.Fatalf("enqueue status %d: %s", w.Code, w.Body.String())
	}
	var j Job
	if err := json.Unmarshal(w.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	return j
}

func (h *failureHarness) runUntil(t *testing.T, id, state string) Job {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		j, err := h.s.job(id)
		if err == nil && j.State == state {
			cancel()
			<-done
			return *j
		}
		time.Sleep(time.Millisecond * 5)
	}
	cancel()
	<-done
	t.Fatalf("job %s did not reach %s", id, state)
	return Job{}
}

func TestGenerationValidationWorkerFailureStatuses(t *testing.T) {
	for _, tc := range []struct {
		mode string
		want int
	}{
		{mode: "validate-422", want: 422},
		{mode: "validate-503", want: 503},
		{mode: "validate-json", want: 503},
		{mode: "validate-disconnect", want: 503},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			h := newFailureHarness(t)
			c := h.createCharacter(t)
			h.setMode(tc.mode)
			body, _ := json.Marshal(map[string]any{"character_id": c.ID, "text": "あ", "seed": 42})
			w := h.raw("POST", "/generations", string(body), "key")
			if w.Code != tc.want {
				t.Fatalf("status %d want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

func TestGenerationSeparatesMalformedJSONFromSemanticValidation(t *testing.T) {
	h := newFailureHarness(t)
	c := h.createCharacter(t)
	if got := h.raw("POST", "/generations", "{", "malformed").Code; got != 400 {
		t.Fatalf("malformed JSON status %d want 400", got)
	}
	body, _ := json.Marshal(map[string]any{"character_id": c.ID, "text": "", "seed": 42})
	if got := h.raw("POST", "/generations", string(body), "semantic").Code; got != 422 {
		t.Fatalf("semantic validation status %d want 422", got)
	}
}

func TestGenerationCancelsTimedOutValidationWorker(t *testing.T) {
	h := newFailureHarness(t)
	c := h.createCharacter(t)
	h.setMode("validate-hang")
	body, _ := json.Marshal(map[string]any{"character_id": c.ID, "text": "あ", "seed": 42})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("POST", "/generations", strings.NewReader(string(body))).WithContext(ctx)
	r.Header.Set("Idempotency-Key", "worker-timeout")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { h.s.Handler().ServeHTTP(w, r); close(done) }()
	select {
	case <-h.validateEntered:
	case <-time.After(time.Second):
		t.Fatal("validation worker was not reached")
	}
	timer := time.AfterFunc(30*time.Millisecond, cancel)
	defer timer.Stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timed out generation request did not return")
	}
	if w.Code != 503 {
		t.Fatalf("timed out worker status %d want 503: %s", w.Code, w.Body.String())
	}
	select {
	case <-h.cancelObserved:
	case <-time.After(time.Second):
		t.Fatal("worker did not observe request cancellation")
	}
	var count int
	if err := h.s.db.QueryRow("SELECT count(*) FROM jobs").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("timed out generation was accepted; jobs=%d", count)
	}
}

func TestSynthesisFailuresArePersistedAndCollected(t *testing.T) {
	for _, mode := range []string{"synth-failure", "synth-invalid-wav", "synth-invalid-metadata"} {
		t.Run(mode, func(t *testing.T) {
			h := newFailureHarness(t)
			c := h.createCharacter(t)
			j := h.enqueue(t, c, "key")
			h.setMode(mode)
			failed := h.runUntil(t, j.ID, "failed")
			if failed.ErrorCode != "synthesis_failed" {
				t.Fatalf("error_code %q", failed.ErrorCode)
			}
			if _, err := os.Stat(h.s.audioPath(j.ID)); !os.IsNotExist(err) {
				t.Fatalf("invalid audio remains: %v", err)
			}
			h.now = failed.ExpiresAt.Add(-time.Nanosecond)
			if err := h.s.GC(); err != nil {
				t.Fatal(err)
			}
			if _, err := h.s.job(j.ID); err != nil {
				t.Fatalf("failed job collected before six-hour expiry: %v", err)
			}
			h.now = *failed.ExpiresAt
			if err := h.s.GC(); err != nil {
				t.Fatal(err)
			}
			if _, err := h.s.job(j.ID); err == nil {
				t.Fatal("failed job retained at six-hour expiry")
			}
		})
	}
}

func TestIdempotencyExpiresAtTwentyFourHourBoundary(t *testing.T) {
	h := newFailureHarness(t)
	c := h.createCharacter(t)
	original := h.enqueue(t, c, "same-key")
	expires := original.CreatedAt.Add(24 * time.Hour)
	h.now = expires.Add(-time.Nanosecond)
	body, _ := json.Marshal(map[string]any{"character_id": c.ID, "text": "あ", "seed": 42})
	w := h.raw("POST", "/generations", string(body), "same-key")
	if w.Code != 202 {
		t.Fatalf("pre-expiry status %d: %s", w.Code, w.Body.String())
	}
	var replay Job
	_ = json.Unmarshal(w.Body.Bytes(), &replay)
	if replay.ID != original.ID {
		t.Fatalf("pre-expiry replay returned %s, want %s", replay.ID, original.ID)
	}
	h.now = expires
	w = h.raw("POST", "/generations", string(body), "same-key")
	if w.Code != 202 {
		t.Fatalf("at-expiry status %d: %s", w.Code, w.Body.String())
	}
	var reused Job
	_ = json.Unmarshal(w.Body.Bytes(), &reused)
	if reused.ID == original.ID {
		t.Fatal("idempotency key still replayed at expiry")
	}
}

func TestAudioExpiresImmediatelyAfterSixHours(t *testing.T) {
	h := newFailureHarness(t)
	c := h.createCharacter(t)
	j := h.enqueue(t, c, "audio-expiry")
	h.runUntil(t, j.ID, "succeeded")
	completed, err := h.s.job(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	expires := *completed.ExpiresAt
	h.now = expires.Add(-time.Nanosecond)
	if got := h.raw("GET", "/generations/"+j.ID+"/audio", "", "").Code; got != 200 {
		t.Fatalf("just before expiry status %d", got)
	}
	h.now = expires.Add(time.Nanosecond)
	if got := h.raw("GET", "/generations/"+j.ID+"/audio", "", "").Code; got != 410 {
		t.Fatalf("after expiry status %d", got)
	}
}
