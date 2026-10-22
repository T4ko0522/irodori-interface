package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"net/http"

	"encoding/base64"
	"encoding/json"
	"github.com/T4ko0522/irodori-interface/internal/auth"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fetchReferences(t *testing.T, h *harness, c Character) []map[string]string {
	t.Helper()
	w := httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/characters/"+c.ID+"/references", nil))
	if w.Code != 200 {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	var out []map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func referenceBody() map[string]any {
	return map[string]any{"references": []any{map[string]string{"wav_base64": base64.StdEncoding.EncodeToString(testWAV())}}}
}

func TestReferenceListAudioAndReplacement(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	old := fetchReferences(t, h, c)
	if len(old) != 1 || old[0]["id"] == "" {
		t.Fatal(old)
	}
	get := func(url string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		h.s.Handler().ServeHTTP(w, httptest.NewRequest("GET", url, nil))
		if w.Code != want {
			t.Fatalf("get %s: %d", url, w.Code)
		}
		if want == 200 && (!bytes.Equal(w.Body.Bytes(), testWAV()) || w.Header().Get("Content-Type") != "audio/wav") {
			t.Fatal("incorrect reference audio")
		}
	}
	get(old[0]["audio_url"], 200)
	b, _ := json.Marshal(referenceBody())
	w := httptest.NewRecorder()
	h.s.Handler().ServeHTTP(w, httptest.NewRequest("PUT", "/characters/"+c.ID+"/references", bytes.NewReader(b)))
	if w.Code != 200 {
		t.Fatalf("replace: %d %s", w.Code, w.Body.String())
	}
	next := fetchReferences(t, h, c)
	if len(next) != 1 || next[0]["id"] == old[0]["id"] {
		t.Fatal(next)
	}
	get(next[0]["audio_url"], 200)
	get(old[0]["audio_url"], 404)
	h.request(t, "PUT", "/characters/"+c.ID+"/references", map[string]any{"references": []any{map[string]string{"wav_base64": "bad"}}}, "", 422)
	after := fetchReferences(t, h, c)
	if after[0]["id"] != next[0]["id"] {
		t.Fatal("invalid replacement changed references")
	}
	files, err := os.ReadDir(filepath.Join(h.cfg.DataDir, "references"))
	if err != nil || len(files) != 2 {
		t.Fatalf("files after rejected update: %v %v", files, err)
	}
}

func TestReferenceReplacementFailuresPreserveOriginalAndCleanFiles(t *testing.T) {
	for _, mode := range []string{"validate-422", "validate-503", "validate-json", "storage"} {
		t.Run(mode, func(t *testing.T) {
			h := newFailureHarness(t)
			c := h.createCharacter(t)
			before := h.raw("GET", "/characters/"+c.ID+"/references", "", "").Body.String()
			want := 503
			if mode == "storage" {
				want = 500
				if _, err := h.s.db.Exec("CREATE TRIGGER fail_reference BEFORE INSERT ON objects WHEN NEW.kind='character' BEGIN SELECT RAISE(FAIL,'storage failed'); END"); err != nil {
					t.Fatal(err)
				}
			} else {
				h.setMode(mode)
				if mode == "validate-422" {
					want = 422
				}
			}
			b, _ := json.Marshal(referenceBody())
			w := h.raw("PUT", "/characters/"+c.ID+"/references", string(b), "")
			if w.Code != want {
				t.Fatalf("status: %d %s", w.Code, w.Body.String())
			}
			after := h.raw("GET", "/characters/"+c.ID+"/references", "", "").Body.String()
			if before != after {
				t.Fatal("original changed")
			}
			files, err := os.ReadDir(filepath.Join(h.cfg.DataDir, "references"))
			if err != nil || len(files) != 1 {
				t.Fatalf("leaked files: %v %v", files, err)
			}
		})
	}
}

func TestReferenceReplacementAndDeletionPreserveAcceptedJobs(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	old := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "old", "seed": 42}, "old", 202)
	h.request(t, "PUT", "/characters/"+c.ID+"/references", referenceBody(), "", 200)
	next := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "new", "seed": 42}, "new", 202)
	oldJob, _ := h.s.job(old["id"].(string))
	newJob, _ := h.s.job(next["id"].(string))
	if oldJob.Input.References[0] == newJob.Input.References[0] {
		t.Fatal("new job uses old reference")
	}
	h.request(t, "DELETE", "/characters/"+c.ID, nil, "", 204)
	for _, j := range []*Job{oldJob, newJob} {
		for _, path := range j.Input.References {
			if _, err := os.Stat(path); err != nil {
				t.Fatal("accepted reference removed", err)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	for _, want := range []*Job{oldJob, newJob} {
		deadline := time.Now().Add(3 * time.Second)
		for {
			got, err := h.s.job(want.ID)
			if err == nil && got.State == "succeeded" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("snapshot job failed after deletion", got, err)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

}

func TestGenerationAcceptedAfterReplacementUsesCurrentReferences(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	h.workerMu.Lock()
	h.validationGate = gate
	h.validationEntered = entered
	h.workerMu.Unlock()
	finished := make(chan struct{})
	var accepted map[string]any
	go func() {
		defer close(finished)
		accepted = h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "racing", "seed": 42}, "racing", 202)
	}()
	<-entered
	// Allow the replacement's validation independently of the pending request.
	h.workerMu.Lock()
	h.validationGate = nil
	h.validationEntered = nil
	h.workerMu.Unlock()
	h.request(t, "PUT", "/characters/"+c.ID+"/references", referenceBody(), "", 200)
	current := fetchReferences(t, h, c)[0]["id"]
	close(gate)
	<-finished
	job, err := h.s.job(accepted["id"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if referenceID(job.Input.References[0]) != current {
		t.Fatal("accepted job retained reference replaced before acceptance")
	}
}

// A valid one-second WAV with metadata exercises file size independently of duration.
func TestLargeReferenceCreationAndReplacement(t *testing.T) {
	h := newHarness(t, 16)
	a, err := auth.Open(filepath.Join(t.TempDir(), "auth.sqlite"), "tts.example.com", func() time.Time { return h.now })
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Add("upload", "Upload", public); err != nil {
		t.Fatal(err)
	}
	handler := a.Wrap(h.s.Handler())
	wav := append(testWAV(), make([]byte, 26<<20)...)
	offset := len(testWAV())
	copy(wav[offset:], "JUNK")
	binary.LittleEndian.PutUint32(wav[offset+4:], uint32(len(wav)-offset-8))
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	references := []referenceInput{{WAV: base64.StdEncoding.EncodeToString(wav)}}
	send := func(method, path, nonce string, input any, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, "https://tts.example.com"+path, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if err := auth.Sign(r, body, "upload", private, h.now, nonce); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
		return w
	}
	created := send(http.MethodPost, "/characters", "create-large-reference-000001", map[string]any{"name": "large", "caption": "caption", "references": references}, 201)
	var c Character
	if err := json.Unmarshal(created.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	send(http.MethodPut, "/characters/"+c.ID+"/references", "replace-large-reference-00001", map[string]any{"references": references}, 200)
}

func TestReferenceDurationUnrestricted(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames int
		count  int
	}{
		{"less_than_one_second", 4000, 1},
		{"over_thirty_seconds", 31 * 8000, 1},
		{"over_previous_total", 121 * 8000, 1},
		{"multiple_over_previous_total", 31 * 8000, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, 16)
			wav := append(testWAV()[:44:44], make([]byte, tc.frames*2)...)
			binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
			binary.LittleEndian.PutUint32(wav[40:], uint32(tc.frames*2))
			refs := make([]referenceInput, tc.count)
			for i := range refs {
				refs[i].WAV = base64.StdEncoding.EncodeToString(wav)
			}
			created := h.post(t, "/characters", map[string]any{"name": "duration", "caption": "caption", "references": refs}, "", 201)
			h.request(t, "PUT", "/characters/"+created["id"].(string)+"/references", map[string]any{"references": refs}, "", 200)
		})
	}
}

func TestEmptyReferenceAudioRejected(t *testing.T) {
	h := newHarness(t, 16)
	wav := testWAV()[:44]
	binary.LittleEndian.PutUint32(wav[4:], 36)
	binary.LittleEndian.PutUint32(wav[40:], 0)
	h.post(t, "/characters", map[string]any{"name": "empty", "caption": "caption", "references": []referenceInput{{WAV: base64.StdEncoding.EncodeToString(wav)}}}, "", 422)
}
