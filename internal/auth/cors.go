package auth

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// CORS must wrap authentication so browsers can read authentication failures.
func CORS(origins []string, next http.Handler) (http.Handler, error) {
	allowed := make(map[string]bool, len(origins))
	for _, origin := range origins {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(origin, "*\r\n") {
			return nil, errors.New("CORS origins must be HTTP(S) origins without paths or wildcards")
		}
		allowed[origin] = true
	}
	methods := map[string]bool{"GET": true, "POST": true, "PATCH": true, "PUT": true, "DELETE": true}
	headers := map[string]bool{"content-type": true, "content-digest": true, "signature-input": true, "signature": true, "idempotency-key": true}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "Origin")
		origin := r.Header.Get("Origin")
		preflight := r.Method == "OPTIONS" && r.Header.Get("Access-Control-Request-Method") != ""
		if preflight {
			w.Header().Add("Vary", "Access-Control-Request-Method")
			w.Header().Add("Vary", "Access-Control-Request-Headers")
			valid := allowed[origin] && methods[r.Header.Get("Access-Control-Request-Method")]
			if requested := r.Header.Get("Access-Control-Request-Headers"); requested != "" {
				for _, h := range strings.Split(requested, ",") {
					if !headers[strings.ToLower(strings.TrimSpace(h))] {
						valid = false
					}
				}
			}
			if !valid {
				http.Error(w, "CORS preflight rejected", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Digest, Signature-Input, Signature, Idempotency-Key")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if allowed[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Expose-Headers", "Location")
		}
		next.ServeHTTP(w, r)
	}), nil
}
