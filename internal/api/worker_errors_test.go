package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestGenerationWorkerValidationErrors(t *testing.T) {
	cases := []struct {
		name, body, code        string
		workerStatus, apiStatus int
	}{
		{"caption", `{"code":"caption_token_limit","message":"secret /private/path"}`, "caption_token_limit", 422, 422},
		{"text", `{"code":"text_token_limit"}`, "text_token_limit", 422, 422},
		{"normalized", `{"code":"invalid_normalized_text"}`, "invalid_normalized_text", 422, 422},
		{"audio", `{"code":"invalid_audio"}`, "invalid_audio", 422, 422},
		{"unknown", `{"code":"secret /private/path"}`, "worker_validation_failed", 422, 422},
		{"malformed", `{`, "worker_validation_failed", 422, 422},
		{"null", `null`, "worker_validation_failed", 422, 422},
		{"trailing", `{"code":"caption_token_limit"}{}`, "worker_validation_failed", 422, 422},
		{"wrong type", `{"code":123}`, "worker_validation_failed", 422, 422},
		{"server error", `{"code":"caption_token_limit"}`, "worker_validation_failed", 500, 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newFailureHarness(t)
			c := h.createCharacter(t)
			h.s.client.Transport = additionValidationTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.workerStatus, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			body, _ := json.Marshal(map[string]any{"character_id": c.ID, "text": "あ"})
			got := h.raw("POST", "/generations", string(body), "error")
			want := `{"code":"` + tc.code + `","message":"` + tc.code + `"}` + "\n"
			if got.Code != tc.apiStatus || got.Body.String() != want {
				t.Fatalf("%d %s", got.Code, got.Body.String())
			}
		})
	}
}

func TestFailedGenerationPreservesSafeWorkerCode(t *testing.T) {
	cases := []struct {
		name, body, code string
		status           int
	}{
		{"duration", `{"code":"audio_duration_limit","message":"secret /private/path"}`, "audio_duration_limit", 422},
		{"caption", `{"code":"caption_token_limit"}`, "caption_token_limit", 422},
		{"inference", `{"code":"inference_failed"}`, "inference_failed", 500},
		{"unknown", `{"code":"secret /private/path"}`, "synthesis_failed", 500},
		{"invalid json", `{`, "synthesis_failed", 422},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newFailureHarness(t)
			c := h.createCharacter(t)
			job := h.enqueue(t, c, "error")
			h.s.client.Transport = additionValidationTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			if worked, err := h.s.process(context.Background()); !worked || err != nil {
				t.Fatalf("%v %v", worked, err)
			}
			got := h.raw("GET", "/generations/"+job.ID, "", "")
			var failed Job
			if err := json.Unmarshal(got.Body.Bytes(), &failed); err != nil {
				t.Fatal(err)
			}
			if failed.State != "failed" || failed.ErrorCode != tc.code {
				t.Fatalf("%+v", failed)
			}
		})
	}
}
