package api

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/T4ko0522/irodori-interface/internal/limits"
)

type referenceInput struct {
	WAV string `json:"wav_base64"`
}
type reference struct {
	ID       string `json:"id"`
	AudioURL string `json:"audio_url"`
}

func referenceID(path string) string { return strings.TrimSuffix(filepath.Base(path), ".wav") }
func referenceList(c storedCharacter) []reference {
	out := make([]reference, 0, len(c.Paths))
	for _, path := range c.Paths {
		rid := referenceID(path)
		out = append(out, reference{rid, "/characters/" + c.ID + "/references/" + rid + "/audio"})
	}
	return out
}
func (s *Server) references(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.loadCharacter(r.PathValue("id"))
	if err != nil {
		fail(w, 404, "not_found")
		return
	}
	reply(w, 200, referenceList(c))
}
func (s *Server) referenceAudio(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	c, err := s.loadCharacter(r.PathValue("id"))
	if err != nil {
		s.mu.Unlock()
		fail(w, 404, "not_found")
		return
	}
	var file *os.File
	for _, path := range c.Paths {
		if referenceID(path) == r.PathValue("reference") {
			file, err = os.Open(path)
			break
		}
	}
	s.mu.Unlock()
	if file == nil || err != nil {
		fail(w, 404, "not_found")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		fail(w, 500, "storage_error")
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	http.ServeContent(w, r, "reference.wav", info.ModTime(), file)
}

// prepareReferences validates the complete set before writing any file. The caller
// owns cleanup until its preset commit succeeds; existing files are never removed.
func (s *Server) prepareReferences(refs []referenceInput) ([]string, int, string) {
	if len(refs) < 1 || len(refs) > 4 {
		return nil, 422, "invalid_reference"
	}
	data := make([][]byte, 0, len(refs))
	total := 0
	for _, ref := range refs {
		b, err := decodeWAV(ref.WAV)
		if err != nil {
			return nil, 422, "invalid_reference"
		}
		_, _, _, err = wavInfo(b)
		if err != nil {
			return nil, 422, "invalid_reference"
		}
		total += len(b)
		if total > limits.ReferenceBytes {
			return nil, 422, "invalid_reference"
		}
		data = append(data, b)
	}
	paths := make([]string, 0, len(data))
	for _, b := range data {
		path := filepath.Join(s.cfg.DataDir, "references", id()+".wav")
		paths = append(paths, path)
		if err := os.WriteFile(path, b, 0600); err != nil {
			removeReferences(paths)
			return nil, 500, "storage_error"
		}
	}
	return paths, 0, ""
}
func removeReferences(paths []string) {
	for _, path := range paths {
		_ = os.Remove(path)
	}
}
func (s *Server) replaceReferences(w http.ResponseWriter, r *http.Request) {
	s.updateReferences(w, r, false)
}
func (s *Server) addReferences(w http.ResponseWriter, r *http.Request) {
	s.updateReferences(w, r, true)
}
func (s *Server) updateReferences(w http.ResponseWriter, r *http.Request, appendOnly bool) {
	var q struct {
		References []referenceInput `json:"references"`
	}
	if !decode(w, r, &q) {
		return
	}
	s.mu.Lock()
	c, err := s.loadCharacter(r.PathValue("id"))
	var style Style
	if err == nil {
		err = s.get("style", c.DefaultStyleID, &style)
	}
	s.mu.Unlock()
	if err != nil {
		fail(w, 404, "not_found")
		return
	}
	originalPaths := slices.Clone(c.Paths)
	if appendOnly && len(originalPaths)+len(q.References) > 4 {
		fail(w, 422, "invalid_reference")
		return
	}
	paths, status, code := s.prepareReferences(q.References)
	if status != 0 {
		fail(w, status, code)
		return
	}
	newPaths := paths
	committed := false
	defer func() {
		if !committed {
			removeReferences(newPaths)
		}
	}()
	if appendOnly {
		paths = append(slices.Clone(originalPaths), newPaths...)
		var total int64
		for _, path := range paths {
			info, err := os.Stat(path)
			if err != nil {
				fail(w, 500, "storage_error")
				return
			}
			total += info.Size()
			if total > limits.ReferenceBytes {
				fail(w, 422, "invalid_reference")
				return
			}
		}
	}
	var validation struct {
		TextTokens    *int `json:"text_tokens"`
		CaptionTokens *int `json:"caption_tokens"`
	}
	status, err = s.worker(r.Context(), "/validate", inference{Text: "確認。", Caption: style.Caption, Model: "small-mf", Steps: 8, MaxSeconds: 30, Seed: 42, References: paths}, &validation)
	if err != nil || validation.TextTokens == nil || validation.CaptionTokens == nil || *validation.TextTokens < 1 || *validation.CaptionTokens < 1 {
		code := "worker_validation_failed"
		if status != 422 {
			status = 503
		} else {
			code = workerErrorCode(err, code)
		}
		fail(w, status, code)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Re-read after worker I/O so concurrent metadata edits are preserved and a
	// deleted character cannot be recreated by the reference update.
	c, err = s.loadCharacter(c.ID)
	if err != nil {
		fail(w, 404, "not_found")
		return
	}
	if !slices.Equal(c.Paths, originalPaths) {
		fail(w, 409, "reference_conflict")
		return
	}
	c.Paths = paths
	if err = s.put("character", c.ID, c); err != nil {
		fail(w, 500, "storage_error")
		return
	}
	committed = true
	status = http.StatusOK
	if appendOnly {
		status = http.StatusCreated
	}
	reply(w, status, referenceList(c))
}

func referenceIndex(c storedCharacter, rid string) int {
	for i, path := range c.Paths {
		if referenceID(path) == rid {
			return i
		}
	}
	return -1
}
func (s *Server) deleteReference(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err := s.loadCharacter(r.PathValue("id"))
	index := referenceIndex(c, r.PathValue("reference"))
	if err != nil || index < 0 {
		fail(w, 404, "not_found")
		return
	}
	if len(c.Paths) == 1 {
		fail(w, 409, "last_reference")
		return
	}
	c.Paths = append(c.Paths[:index], c.Paths[index+1:]...)
	if err := s.put("character", c.ID, c); err != nil {
		fail(w, 500, "storage_error")
		return
	}
	reply(w, 200, referenceList(c))
}
func (s *Server) trimReference(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Start *float64 `json:"start_seconds"`
		End   *float64 `json:"end_seconds"`
	}
	if !decode(w, r, &q) {
		return
	}
	s.mu.Lock()
	c, err := s.loadCharacter(r.PathValue("id"))
	index := referenceIndex(c, r.PathValue("reference"))
	var style Style
	if err == nil && index >= 0 {
		err = s.get("style", c.DefaultStyleID, &style)
	}
	s.mu.Unlock()
	if err != nil || index < 0 {
		fail(w, 404, "not_found")
		return
	}
	if q.Start == nil || q.End == nil {
		fail(w, 422, "invalid_reference")
		return
	}
	originalPaths := slices.Clone(c.Paths)
	source, err := os.ReadFile(c.Paths[index])
	if err != nil {
		fail(w, 500, "storage_error")
		return
	}
	audio, err := trimWAV(source, *q.Start, *q.End)
	if err != nil {
		fail(w, 422, "invalid_reference")
		return
	}
	path := filepath.Join(s.cfg.DataDir, "references", id()+".wav")
	committed := false
	defer func() {
		if !committed {
			removeReferences([]string{path})
		}
	}()
	if err = os.WriteFile(path, audio, 0600); err != nil {
		fail(w, 500, "storage_error")
		return
	}
	paths := slices.Clone(c.Paths)
	paths[index] = path
	var validation struct {
		TextTokens    *int `json:"text_tokens"`
		CaptionTokens *int `json:"caption_tokens"`
	}
	status, err := s.worker(r.Context(), "/validate", inference{Text: "確認。", Caption: style.Caption, Model: "small-mf", Steps: 8, MaxSeconds: 30, Seed: 42, References: paths}, &validation)
	if err != nil || validation.TextTokens == nil || validation.CaptionTokens == nil || *validation.TextTokens < 1 || *validation.CaptionTokens < 1 {
		code := "worker_validation_failed"
		if status != 422 {
			status = 503
		} else {
			code = workerErrorCode(err, code)
		}
		fail(w, status, code)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, err = s.loadCharacter(c.ID)
	if err != nil {
		fail(w, 404, "not_found")
		return
	}
	if !slices.Equal(c.Paths, originalPaths) {
		fail(w, 409, "reference_conflict")
		return
	}
	c.Paths = paths
	if err = s.put("character", c.ID, c); err != nil {
		fail(w, 500, "storage_error")
		return
	}
	committed = true
	reply(w, 200, referenceList(c))
}
