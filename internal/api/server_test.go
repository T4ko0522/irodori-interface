package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestEmptyCharacters(t *testing.T) {
	s, err := Open(Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/characters", nil))
	if w.Code != 200 || w.Body.String() != "[]\n" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestGenerationLifecycle(t *testing.T) {
	h := newHarness(t, 2)
	c := h.character(t)
	job := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは", "seed": 42}, "one", 202)
	jid := job["id"].(string)
	if job["steps"] != float64(8) || job["model"] != "small-mf" || job["style_id"] != c.DefaultStyleID {
		t.Fatal(job)
	}
	h.request(t, "PATCH", "/characters/"+c.ID+"/styles/"+c.DefaultStyleID, map[string]any{"caption": "changed"}, "", 200)
	h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは", "seed": 42}, "one", 202)
	h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "別"}, "one", 409)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		j := h.request(t, "GET", "/generations/"+jid, nil, "", 200)
		if j["state"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(j)
		}
		time.Sleep(time.Millisecond * 5)
	}
	h.workerMu.Lock()
	got := h.synth
	h.workerMu.Unlock()
	if got.Caption != "caption" || got.Seed != 42 {
		t.Fatal(got)
	}
	h.request(t, "GET", "/generations/"+jid+"/audio", nil, "", 200)
	h.clockMu.Lock()
	h.now = h.now.Add(6 * time.Hour)
	h.clockMu.Unlock()
	h.request(t, "GET", "/generations/"+jid+"/audio", nil, "", 410)
	list := h.request(t, "GET", "/generations", nil, "", 200)
	items := list["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["downloadable"] != false {
		t.Fatal(list)
	}
	if e := h.s.GC(); e != nil {
		t.Fatal(e)
	}
	h.request(t, "GET", "/generations/"+jid, nil, "", 404)
	h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは", "seed": 42}, "one", 410)
}

func TestQueueIdempotencyCancellationAndRestart(t *testing.T) {
	h := newHarness(t, 1)
	c := h.character(t)
	body := map[string]any{"character_id": c.ID, "text": "あ", "model": "small", "seed": 42}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			b, _ := json.Marshal(body)
			r := httptest.NewRequest("POST", "/generations", bytes.NewReader(b))
			r.Header.Set("Idempotency-Key", "same")
			w := httptest.NewRecorder()
			h.s.Handler().ServeHTTP(w, r)
			if w.Code != 202 {
				t.Errorf("%d %s", w.Code, w.Body.String())
				return
			}
			var j Job
			_ = json.Unmarshal(w.Body.Bytes(), &j)
			if j.Steps != 40 {
				t.Error(j.Steps)
			}
			ids <- j.ID
		}()
	}
	wg.Wait()
	close(ids)
	one := ""
	for v := range ids {
		if one != "" && v != one {
			t.Fatal("duplicate jobs")
		}
		one = v
	}
	h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "い"}, "two", 429)
	h.post(t, "/generations/"+one+"/cancellations", nil, "", 200)
	h.post(t, "/generations/"+one+"/cancellations", nil, "", 409)
	j := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "い"}, "two", 202)
	if e := h.s.Close(); e != nil {
		t.Fatal(e)
	}
	s, e := Open(h.cfg)
	if e != nil {
		t.Fatal(e)
	}
	h.s = s
	h.request(t, "GET", "/generations/"+j["id"].(string), nil, "", 200)
	h.request(t, "DELETE", "/characters/"+c.ID, nil, "", 204)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		v := h.request(t, "GET", "/generations/"+j["id"].(string), nil, "", 200)
		if v["state"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(v)
		}
		time.Sleep(time.Millisecond * 5)
	}
}

func TestPresetValidation(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	h.request(t, "DELETE", "/characters/"+c.ID+"/styles/"+c.DefaultStyleID, nil, "", 409)
	h.request(t, "PATCH", "/characters/"+c.ID, map[string]any{"default_style_id": "missing"}, "", 422)
	h.post(t, "/characters", map[string]any{"name": "x", "caption": "x", "references": []any{map[string]string{"wav_base64": "bad"}}}, "", 422)
	h.post(t, "/characters", map[string]any{"unknown": true}, "", 400)
	for _, steps := range []int{0, 5, 40} {
		h.post(t, "/generations", map[string]any{"text": "x", "character_id": c.ID, "steps": steps}, "bad", 422)
	}
	for _, steps := range []int{4, 8, 16} {
		h.post(t, "/generations", map[string]any{"text": "x", "character_id": c.ID, "steps": steps, "seed": 42}, strconv.Itoa(steps), 202)
	}
	h.request(t, "GET", "/generations?cursor=not-a-cursor", nil, "", 400)
}

type harness struct {
	s                 *Server
	cfg               Config
	now               time.Time
	clockMu           sync.Mutex
	workerMu          sync.Mutex
	validationGate    chan struct{}
	validationEntered chan struct{}
	synth             inference
}

func newHarness(t *testing.T, limit int) *harness {
	t.Helper()
	h := &harness{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	dir := t.TempDir()
	socketDir, err := os.MkdirTemp("/tmp", "irodori-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(socketDir) })
	socket := filepath.Join(socketDir, "worker.sock")
	ln, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	worker := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in inference
		if json.NewDecoder(r.Body).Decode(&in) != nil {
			w.WriteHeader(400)
			return
		}
		if in.MaxSeconds < 1 || in.MaxSeconds > 120 {
			t.Errorf("invalid worker max_seconds: %d", in.MaxSeconds)
			w.WriteHeader(400)
			return
		}
		if r.URL.Path == "/validate" {
			h.workerMu.Lock()
			gate, entered := h.validationGate, h.validationEntered
			h.workerMu.Unlock()
			if gate != nil {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-gate
			}
			reply(w, 200, map[string]int{"text_tokens": 3, "caption_tokens": 3})
			return
		}
		h.workerMu.Lock()
		h.synth = in
		h.workerMu.Unlock()
		if e := os.WriteFile(in.OutputPath, testWAV(), 0600); e != nil {
			t.Error(e)
			w.WriteHeader(500)
			return
		}
		reply(w, 200, map[string]int{"sample_rate": 8000, "frames": 8000})
	})}
	go worker.Serve(ln)
	t.Cleanup(func() { worker.Close() })
	h.cfg = Config{DataDir: dir, WorkerSocket: socket, QueueLimit: limit, Now: func() time.Time { h.clockMu.Lock(); defer h.clockMu.Unlock(); return h.now }}
	h.s, e = Open(h.cfg)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { h.s.Close() })
	return h
}
func (h *harness) request(t *testing.T, method, path string, body any, key string, status int) map[string]any {
	t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(b))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, status, w.Body.String())
	}
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}
func (h *harness) post(t *testing.T, path string, body any, key string, status int) map[string]any {
	return h.request(t, "POST", path, body, key, status)
}
func (h *harness) character(t *testing.T) Character {
	v := h.post(t, "/characters", map[string]any{"name": "character", "caption": "caption", "references": []any{map[string]any{"wav_base64": base64.StdEncoding.EncodeToString(testWAV())}}}, "", 201)
	return Character{ID: v["id"].(string), DefaultStyleID: v["default_style_id"].(string)}
}
func testWAV() []byte {
	b := make([]byte, 44+16000)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)-8))
	copy(b[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(b[16:], 16)
	binary.LittleEndian.PutUint16(b[20:], 1)
	binary.LittleEndian.PutUint16(b[22:], 1)
	binary.LittleEndian.PutUint32(b[24:], 8000)
	binary.LittleEndian.PutUint32(b[28:], 16000)
	binary.LittleEndian.PutUint16(b[32:], 2)
	binary.LittleEndian.PutUint16(b[34:], 16)
	copy(b[36:], "data")
	binary.LittleEndian.PutUint32(b[40:], 16000)
	return b
}

func TestPaginationAndGCFailureRetry(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	for _, key := range []string{"one", "two", "three"} {
		h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "あ", "seed": 42}, key, 202)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		list := h.request(t, "GET", "/generations", nil, "", 200)
		if len(list["items"].([]any)) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(list)
		}
		time.Sleep(time.Millisecond * 5)
	}
	first := h.request(t, "GET", "/generations?limit=2", nil, "", 200)
	second := h.request(t, "GET", "/generations?limit=2&cursor="+first["next_cursor"].(string), nil, "", 200)
	cursorItem := first["items"].([]any)[1].(map[string]any)["id"].(string)
	db, err := sql.Open("sqlite", filepath.Join(h.cfg.DataDir, "api.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DELETE FROM jobs WHERE id=?", cursorItem); err != nil {
		t.Fatal(err)
	}
	db.Close()
	afterDeletion := h.request(t, "GET", "/generations?limit=2&cursor="+first["next_cursor"].(string), nil, "", 200)
	if len(afterDeletion["items"].([]any)) != 1 {
		t.Fatal(afterDeletion)
	}

	a, b := first["items"].([]any), second["items"].([]any)
	if len(a) != 2 || len(b) != 1 || a[0].(map[string]any)["id"].(string) <= a[1].(map[string]any)["id"].(string) || a[1].(map[string]any)["id"].(string) <= b[0].(map[string]any)["id"].(string) {
		t.Fatal(first, second)
	}
	jid := a[0].(map[string]any)["id"].(string)
	p := filepath.Join(h.cfg.DataDir, "audio", jid+".wav")
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e := os.Mkdir(p, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(p, "occupied"), []byte("x"), 0600); e != nil {
		t.Fatal(e)
	}
	h.clockMu.Lock()
	h.now = h.now.Add(6 * time.Hour)
	h.clockMu.Unlock()
	if h.s.GC() == nil {
		t.Fatal("expected deletion failure")
	}
	h.request(t, "GET", "/generations/"+jid, nil, "", 200)
	h.request(t, "GET", "/generations/"+b[0].(map[string]any)["id"].(string), nil, "", 404)
	if e := os.RemoveAll(p); e != nil {
		t.Fatal(e)
	}
	if e := h.s.GC(); e != nil {
		t.Fatal(e)
	}
	h.request(t, "GET", "/generations/"+jid, nil, "", 404)
}

func TestRestartMarksInterruptedRunningFailed(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	v := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "あ", "seed": 42}, "one", 202)
	jid := v["id"].(string)
	if e := h.s.Close(); e != nil {
		t.Fatal(e)
	}
	db, e := sql.Open("sqlite", filepath.Join(h.cfg.DataDir, "api.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	var blob []byte
	if e = db.QueryRow("SELECT data FROM jobs WHERE id=?", jid).Scan(&blob); e != nil {
		t.Fatal(e)
	}
	var record map[string]any
	if e = json.Unmarshal(blob, &record); e != nil {
		t.Fatal(e)
	}
	record["state"] = "running"
	blob, _ = json.Marshal(record)
	if _, e = db.Exec("UPDATE jobs SET state='running',data=? WHERE id=?", blob, jid); e != nil {
		t.Fatal(e)
	}
	db.Close()
	stale := filepath.Join(h.cfg.DataDir, "audio", jid+".wav")
	if e = os.WriteFile(stale, testWAV(), 0600); e != nil {
		t.Fatal(e)
	}
	h.s, e = Open(h.cfg)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(stale); !os.IsNotExist(e) {
		t.Fatal("interrupted output remains", e)
	}
	got := h.request(t, "GET", "/generations/"+jid, nil, "", 200)
	if got["state"] != "failed" || got["error_code"] != "interrupted" {
		t.Fatal(got)
	}
}

func TestValidationDoesNotBlockMetadata(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	h.workerMu.Lock()
	h.validationGate = gate
	h.validationEntered = entered
	h.workerMu.Unlock()
	accepted := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	defer func() { release(); <-accepted }()
	go func() {
		defer close(accepted)
		h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "あ", "seed": 42}, "one", 202)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("worker validation not reached")
	}
	fetched := make(chan struct{})
	go func() { defer close(fetched); h.request(t, "GET", "/characters/"+c.ID, nil, "", 200) }()
	select {
	case <-fetched:
	case <-time.After(time.Second):
		t.Fatal("metadata blocked by validation")
	}
}

func TestTerminalPersistenceRetriesAfterStorageFailure(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	v := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "あ", "seed": 42}, "one", 202)
	jid := v["id"].(string)
	db, e := sql.Open("sqlite", filepath.Join(h.cfg.DataDir, "api.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE TRIGGER fail_terminal BEFORE INSERT ON jobs WHEN NEW.state='succeeded' BEGIN SELECT RAISE(FAIL,'temporary storage failure'); END"); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		h.workerMu.Lock()
		called := h.synth.OutputPath != ""
		h.workerMu.Unlock()
		if called {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker not called")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	got := h.request(t, "GET", "/generations/"+jid, nil, "", 200)
	if got["state"] != "running" {
		t.Fatal(got)
	}
	if _, e = db.Exec("DROP TRIGGER fail_terminal"); e != nil {
		t.Fatal(e)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		got = h.request(t, "GET", "/generations/"+jid, nil, "", 200)
		if got["state"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("completion was not retried", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestQueuedTransitionRetriesAfterStorageFailure(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	v := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "あ", "seed": 42}, "one", 202)
	jid := v["id"].(string)
	db, e := sql.Open("sqlite", filepath.Join(h.cfg.DataDir, "api.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("CREATE TRIGGER fail_running BEFORE INSERT ON jobs WHEN NEW.state='running' BEGIN SELECT RAISE(FAIL,'temporary storage failure'); END"); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	time.Sleep(50 * time.Millisecond)
	got := h.request(t, "GET", "/generations/"+jid, nil, "", 200)
	if got["state"] != "queued" {
		t.Fatal(got)
	}
	if _, e = db.Exec("DROP TRIGGER fail_running"); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		got = h.request(t, "GET", "/generations/"+jid, nil, "", 200)
		if got["state"] == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queued job was not retried", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestIdempotencyRetentionUsesNanosecondBoundary(t *testing.T) {
	h := newHarness(t, 16)
	h.clockMu.Lock()
	h.now = h.now.Add(123456789 * time.Nanosecond)
	h.clockMu.Unlock()
	c := h.character(t)
	body := map[string]any{"character_id": c.ID, "text": "あ", "seed": 42}
	original := h.post(t, "/generations", body, "boundary", 202)
	h.clockMu.Lock()
	h.now = h.now.Add(24*time.Hour - 100*time.Nanosecond)
	h.clockMu.Unlock()
	if e := h.s.GC(); e != nil {
		t.Fatal(e)
	}
	replay := h.post(t, "/generations", body, "boundary", 202)
	if replay["id"] != original["id"] {
		t.Fatal("idempotency entry expired before 24 hours")
	}
	changed := map[string]any{"character_id": c.ID, "text": "い", "seed": 42}
	h.post(t, "/generations", changed, "boundary", 409)
	h.clockMu.Lock()
	h.now = h.now.Add(100 * time.Nanosecond)
	h.clockMu.Unlock()
	if e := h.s.GC(); e != nil {
		t.Fatal(e)
	}
	next := h.post(t, "/generations", changed, "boundary", 202)
	if next["id"] == original["id"] {
		t.Fatal("idempotency entry retained at 24 hours")
	}
}
