// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

// Package ng serves Alertmanager NG assets, diagnostics and scoped confirmation links.
package ng

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/prometheus/alertmanager/notify/chain"
)

//go:embed VERSION
var build string

//go:embed UPSTREAM
var upstream string

//go:embed delivery.html
var page string

//go:embed delivery.js delivery.css site/shared
var assets embed.FS

type journal interface {
	Snapshot(context.Context) (chain.Status, error)
	Acknowledge(context.Context, string) (bool, error)
	Preview(context.Context, string) (int, error)
	Recover(context.Context, string) error
}

type server struct {
	store  journal
	origin string
	admin  string
}

// Register adds the NG surface alongside the upstream HTTP API.
func Register(mux *http.ServeMux, reg prometheus.Registerer, prefix, baseURL, tokenFile string, store *chain.Store) error {
	s := server{}
	if store != nil {
		s.store = store
	}
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(baseURL, "?#") || strings.HasSuffix(u.Host, ":") {
			return errors.New("ng.ack-base-url requires a private HTTPS base URL without credentials, query or fragment")
		}
		// Match the browser's serialized origin rather than the literal URL.
		host := strings.ToLower(u.Host)
		if port := u.Port(); port != "" {
			n, err := strconv.ParseUint(port, 10, 16)
			if err != nil || n == 0 {
				return errors.New("invalid ng.ack-base-url port")
			}
			host = strings.TrimSuffix(host, ":"+port)
			if n != 443 {
				host += ":" + strconv.FormatUint(n, 10)
			}
		}
		s.origin = "https://" + host
	}
	if tokenFile != "" {
		b, err := os.ReadFile(tokenFile)
		if err != nil {
			return fmt.Errorf("read recovery token: %w", err)
		}
		s.admin = strings.TrimSpace(string(b))
		if strings.ContainsAny(s.admin, "\r\n") {
			return errors.New("recovery token must be one line")
		}
		if len(s.admin) < 32 {
			return errors.New("recovery token must be at least 32 characters")
		}
	}
	labels := prometheus.Labels{"version": strings.TrimSpace(build), "upstream_version": strings.TrimPrefix(strings.Fields(upstream)[0], "v")}
	gauge := prometheus.NewGauge(prometheus.GaugeOpts{Name: "alertmanager_ng_build_info", Help: "Alertmanager NG release and upstream versions.", ConstLabels: labels})
	gauge.Set(1)
	if err := reg.Register(gauge); err != nil {
		return err
	}
	base := strings.TrimSuffix(prefix, "/") + "/ng"
	mux.Handle(base+"/", http.StripPrefix(base, s))
	return nil
}

func (s server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	if r.Method == http.MethodGet {
		switch r.URL.Path {
		case "/ack", "/delivery":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, strings.ReplaceAll(page, "@VERSION@", html.EscapeString(strings.TrimSpace(build))))
			return
		case "/delivery.js", "/delivery.css":
			serveAsset(w, r, r.URL.Path[1:])
			return
		}
		if name, ok := strings.CutPrefix(r.URL.Path, "/assets/"); ok {
			serveAsset(w, r, "site/shared/"+name)
			return
		}
	}
	if s.store == nil {
		http.Error(w, "Persistent delivery is disabled in cluster mode.", http.StatusServiceUnavailable)
		return
	}
	var result any
	var err error
	switch {
	case r.URL.Path == "/api/status" && r.Method == http.MethodGet:
		result, err = s.store.Snapshot(r.Context())
	case r.Method == http.MethodPost:
		if len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "Expected JSON", http.StatusUnsupportedMediaType)
			return
		}
		var in struct {
			Token    string
			Receiver string
		}
		body := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		body.DisallowUnknownFields()
		if body.Decode(&in) != nil || body.Decode(&struct{}{}) != io.EOF {
			http.Error(w, "Invalid request", http.StatusBadRequest)
			return
		}
		switch r.URL.Path {
		case "/api/recover":
			if s.admin == "" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("X-NG-Recovery")) != 1 || subtle.ConstantTimeCompare([]byte(s.admin), []byte(r.Header.Get("X-NG-Recovery"))) != 1 {
				http.Error(w, "Recovery requires a configured operator token", http.StatusForbidden)
				return
			}
			if in.Receiver == "" || in.Token != "" {
				http.Error(w, "Expected a receiver name", http.StatusBadRequest)
				return
			}
			err = s.store.Recover(r.Context(), in.Receiver)
			if errors.Is(err, sql.ErrNoRows) {
				http.Error(w, "Unknown receiver", http.StatusNotFound)
				return
			}
			result = map[string]bool{"recovered": err == nil}
		case "/api/preview", "/api/ack":
			if s.origin == "" || len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != s.origin {
				http.Error(w, "Invalid origin", http.StatusForbidden)
				return
			}
			raw, e := base64.RawURLEncoding.Strict().DecodeString(in.Token)
			if e != nil || len(raw) != 32 || len(in.Token) != 43 || in.Receiver != "" {
				http.Error(w, "Invalid link", http.StatusBadRequest)
				return
			}
			if r.URL.Path == "/api/preview" {
				var n int
				n, err = s.store.Preview(r.Context(), in.Token)
				result = map[string]int{"count": n}
			} else {
				var ok bool
				ok, err = s.store.Acknowledge(r.Context(), in.Token)
				result = map[string]bool{"acknowledged": ok}
			}
		default:
			http.NotFound(w, r)
			return
		}
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Delivery journal unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	kind := map[string]string{
		".css": "text/css; charset=utf-8",
		".js":  "text/javascript; charset=utf-8",
		".svg": "image/svg+xml",
	}[path.Ext(name)]
	data, err := assets.ReadFile(name)
	if kind == "" || err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(data)
}
