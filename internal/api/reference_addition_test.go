package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/T4ko0522/irodori-interface/internal/limits"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReferenceAdditionPreservesExistingAudioAndOrder(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	before := fetchReferences(t, h, c)
	added := testWAV()
	added[len(added)-1] = 42
	refs := []referenceInput{{WAV: base64.StdEncoding.EncodeToString(added)}, {WAV: base64.StdEncoding.EncodeToString(testWAV())}}
	h.request(t, "POST", "/characters/"+c.ID+"/references", map[string]any{"references": refs}, "", 201)
	after := fetchReferences(t, h, c)
	if len(after) != 3 || after[0]["id"] != before[0]["id"] || after[1]["id"] == after[2]["id"] {
		t.Fatal(after)
	}
	h.request(t, "POST", "/characters/"+c.ID+"/references", referenceBody(), "", 201)
	if refs := fetchReferences(t, h, c); len(refs) != 4 {
		t.Fatal(refs)
	}
	for i, want := range [][]byte{testWAV(), added, testWAV()} {
		w := httptest.NewRecorder()
		h.s.Handler().ServeHTTP(w, httptest.NewRequest("GET", after[i]["audio_url"], nil))
		if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), want) {
			t.Fatalf("audio %d changed: %d", i, w.Code)
		}
	}
}

func TestReferenceAdditionLimits(t *testing.T) {
	for _, tc := range []struct {
		name string
		body any
	}{
		{"missing", map[string]any{}}, {"null", map[string]any{"references": nil}},
		{"empty", map[string]any{"references": []referenceInput{}}},
		{"invalid_wav", map[string]any{"references": []referenceInput{{WAV: "bad"}}}},
		{"over_four", map[string]any{"references": []referenceInput{{WAV: base64.StdEncoding.EncodeToString(testWAV())}, {WAV: base64.StdEncoding.EncodeToString(testWAV())}, {WAV: base64.StdEncoding.EncodeToString(testWAV())}, {WAV: base64.StdEncoding.EncodeToString(testWAV())}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, 16)
			c := h.character(t)
			before := fetchReferences(t, h, c)
			h.request(t, "POST", "/characters/"+c.ID+"/references", tc.body, "", 422)
			after := fetchReferences(t, h, c)
			if len(after) != 1 || after[0]["id"] != before[0]["id"] {
				t.Fatal(after)
			}
			files, err := os.ReadDir(filepath.Join(h.cfg.DataDir, "references"))
			if err != nil || len(files) != 1 {
				t.Fatal("leaked files", err)
			}
		})
	}
	for _, delta := range []int64{0, 1} {
		t.Run(fmt.Sprint("capacity_", delta), func(t *testing.T) {
			h := newHarness(t, 16)
			c := h.character(t)
			stored, err := h.s.loadCharacter(c.ID)
			if err != nil {
				t.Fatal(err)
			}
			// Sparse files exercise total stored size without allocating a 500 MB upload.
			if err := os.Truncate(stored.Paths[0], limits.ReferenceBytes-int64(len(testWAV()))+delta); err != nil {
				t.Fatal(err)
			}
			want := 201
			if delta > 0 {
				want = 422
			}
			h.request(t, "POST", "/characters/"+c.ID+"/references", referenceBody(), "", want)
			files, err := os.ReadDir(filepath.Join(h.cfg.DataDir, "references"))
			wantFiles := 2
			if delta > 0 {
				wantFiles = 1
			}
			if err != nil || len(files) != wantFiles {
				t.Fatal("unexpected files", len(files), err)
			}
		})
	}
	h := newHarness(t, 16)
	h.request(t, "POST", "/characters/missing/references", referenceBody(), "", 404)
}

func TestReferenceAdditionFailuresPreserveExistingFiles(t *testing.T) {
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
			body, _ := json.Marshal(referenceBody())
			w := h.raw("POST", "/characters/"+c.ID+"/references", string(body), "")
			if w.Code != want {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			if after := h.raw("GET", "/characters/"+c.ID+"/references", "", "").Body.String(); after != before {
				t.Fatal("existing list changed")
			}
			files, err := os.ReadDir(filepath.Join(h.cfg.DataDir, "references"))
			if err != nil || len(files) != 1 {
				t.Fatal("leaked files", err)
			}
		})
	}
}

func TestReferenceAdditionConcurrentChanges(t *testing.T) {
	for _, mode := range []string{"reference", "character_deleted", "metadata"} {
		t.Run(mode, func(t *testing.T) {
			h := newHarness(t, 16)
			c := h.character(t)
			before := fetchReferences(t, h, c)
			gate := make(chan struct{})
			entered := make(chan struct{}, 1)
			h.workerMu.Lock()
			h.validationGate = gate
			h.validationEntered = entered
			h.workerMu.Unlock()
			body, _ := json.Marshal(referenceBody())
			result := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				w := httptest.NewRecorder()
				h.s.Handler().ServeHTTP(w, httptest.NewRequest("POST", "/characters/"+c.ID+"/references", bytes.NewReader(body)))
				result <- w
			}()
			<-entered
			// Other updates may validate independently while the addition is pending.
			h.workerMu.Lock()
			h.validationGate = nil
			h.validationEntered = nil
			h.workerMu.Unlock()
			want := 201
			wantFiles := 2
			switch mode {
			case "reference":
				h.request(t, "PUT", "/characters/"+c.ID+"/references", referenceBody(), "", 200)
				want = 409
			case "character_deleted":
				h.request(t, "DELETE", "/characters/"+c.ID, nil, "", 204)
				want = 404
				wantFiles = 1
			case "metadata":
				h.request(t, "PATCH", "/characters/"+c.ID, map[string]any{"name": "updated name"}, "", 200)
			}
			close(gate)
			w := <-result
			if w.Code != want {
				t.Fatalf("status: %d %s", w.Code, w.Body.String())
			}
			if mode == "metadata" {
				stored, err := h.s.loadCharacter(c.ID)
				if err != nil || stored.Name != "updated name" || len(stored.Paths) != 2 || referenceID(stored.Paths[0]) != before[0]["id"] {
					t.Fatal("metadata lost", stored, err)
				}
			}
			if mode == "reference" {
				after := fetchReferences(t, h, c)
				if len(after) != 1 || after[0]["id"] == before[0]["id"] {
					t.Fatal("reference update lost", after)
				}
			}
			files, err := os.ReadDir(filepath.Join(h.cfg.DataDir, "references"))
			if err != nil || len(files) != wantFiles {
				t.Fatal("leaked files", len(files), err)
			}
		})
	}
}

type additionValidationTransport func(*http.Request) (*http.Response, error)

func (f additionValidationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReferenceAdditionValidatesCompleteSet(t *testing.T) {
	h := newHarness(t, 16)
	c := h.character(t)
	stored, err := h.s.loadCharacter(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	h.s.client.Transport = additionValidationTransport(func(r *http.Request) (*http.Response, error) {
		called = true
		var input inference
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if r.URL.Path != "/validate" || len(input.References) != 2 || input.References[0] != stored.Paths[0] || input.References[1] == stored.Paths[0] {
			t.Fatal("incomplete validation set", input)
		}
		audio, err := os.ReadFile(input.References[1])
		if err != nil || !bytes.Equal(audio, testWAV()) {
			t.Fatal("new audio unavailable to worker", err)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"text_tokens":3,"caption_tokens":3}`))}, nil
	})
	h.request(t, "POST", "/characters/"+c.ID+"/references", referenceBody(), "", 201)
	if !called {
		t.Fatal("worker validation skipped")
	}
}
