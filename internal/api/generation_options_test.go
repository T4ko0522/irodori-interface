package api

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
)

func TestGenerationMaxSecondsSnapshot(t *testing.T) {
	for _, seconds := range []int{1, 120} {
		t.Run(fmt.Sprint(seconds), func(t *testing.T) {
			h := newHarness(t, 2)
			c := h.character(t)
			job := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは", "max_seconds": seconds}, "length", 202)
			if job["max_seconds"] != float64(seconds) {
				t.Fatal(job)
			}
			if err := h.s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err := Open(h.cfg)
			if err != nil {
				t.Fatal(err)
			}
			h.s = s
			saved := h.request(t, "GET", "/generations/"+job["id"].(string), nil, "", 200)
			if saved["max_seconds"] != float64(seconds) {
				t.Fatal(saved)
			}
			worked, err := s.process(context.Background())
			if err != nil || !worked {
				t.Fatalf("process: %v %v", worked, err)
			}
			h.workerMu.Lock()
			input := h.synth
			h.workerMu.Unlock()
			if input.MaxSeconds != seconds {
				t.Fatal(input)
			}
		})
	}
}

func TestGenerationMaxSecondsValidationAndDefault(t *testing.T) {
	h := newHarness(t, 4)
	c := h.character(t)
	job := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは"}, "default", 202)
	if job["max_seconds"] != float64(30) {
		t.Fatal(job)
	}
	for _, seconds := range []any{0, -1, 121} {
		got := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは", "max_seconds": seconds}, "invalid", 422)
		if got["code"] != "invalid_max_seconds" {
			t.Fatal(got)
		}
	}
	for _, seconds := range []any{1.5, "30", true} {
		h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは", "max_seconds": seconds}, "invalid", 400)
	}
}

func TestQueuedGenerationWithoutMaxSecondsUsesDefault(t *testing.T) {
	h := newHarness(t, 2)
	c := h.character(t)
	job := h.post(t, "/generations", map[string]any{"character_id": c.ID, "text": "こんにちは"}, "old", 202)
	var raw []byte
	if err := h.s.db.QueryRow("SELECT data FROM jobs WHERE id=?", job["id"]).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	delete(stored, "max_seconds")
	delete(stored["snapshot"].(map[string]any), "max_seconds")
	raw, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.s.db.Exec("UPDATE jobs SET data=? WHERE id=?", raw, job["id"]); err != nil {
		t.Fatal(err)
	}
	saved := h.request(t, "GET", "/generations/"+job["id"].(string), nil, "", 200)
	if saved["max_seconds"] != float64(30) {
		t.Fatal(saved)
	}
	worked, err := h.s.process(context.Background())
	if err != nil || !worked {
		t.Fatalf("process: %v %v", worked, err)
	}
	h.workerMu.Lock()
	input := h.synth
	h.workerMu.Unlock()
	if input.MaxSeconds != 30 {
		t.Fatal(input)
	}
}
