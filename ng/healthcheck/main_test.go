// SPDX-License-Identifier: Apache-2.0

package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthy(t *testing.T) {
	t.Parallel()
	h := http.NewServeMux()
	h.HandleFunc("/-/healthy", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("OK")) })
	h.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("login")) })
	h.Handle("/redirect", http.RedirectHandler("/-/healthy", http.StatusFound))
	s := httptest.NewServer(h)
	defer s.Close()
	for path, want := range map[string]bool{"/-/healthy": true, "/login": false, "/redirect": false, "/missing": false} {
		if healthy(s.URL+path) != want {
			t.Errorf("wrong liveness for %s", path)
		}
	}
}
