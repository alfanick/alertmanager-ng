// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/common/model"

	"github.com/prometheus/alertmanager/alert"
)

type alertLookup interface {
	Get(model.Fingerprint) (*alert.Alert, error)
}

// NewGrafana reads the operator's settings once, before notifications start.
func NewGrafana(filename string) (*Grafana, error) {
	config, err := loadGraphConfig(filename)
	if err != nil {
		return nil, err
	}
	return &Grafana{config: config, client: &http.Client{
		Timeout:       25 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Register exposes display preferences and optional on-demand PNGs.
// The renderer never accepts a query, time range, token or server from a client.
func (g *Grafana) Register(mux *http.ServeMux, prefix string, alerts alertLookup) {
	config := g.config
	base := strings.TrimRight(prefix, "/") + "/ng/api/grafana"
	mux.HandleFunc("GET "+base, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"url": config.URL, "uid": config.Datasource, "prometheus": config.Prometheus,
			"buffer":  time.Duration(config.Buffer).Milliseconds(),
			"refresh": time.Duration(config.Refresh).Milliseconds(),
			"images":  config.TokenFile != "",
		})
	})
	if config.TokenFile != "" {
		mux.Handle("GET "+base+"/{fingerprint}/{start}", newGraphServer(alerts, g))
	}
}

type graphWindow struct {
	from, to time.Time
}

// EndsAt is a rolling expiry for a firing alert. UpdatedAt is the last
// observation we actually have. A real resolution closes the occurrence.
func lastObservation(a *alert.Alert, now time.Time) time.Time {
	if !a.Timeout && !a.EndsAt.Before(a.StartsAt) && !a.EndsAt.After(now) {
		return a.EndsAt
	}
	if a.UpdatedAt.Before(a.StartsAt) {
		return a.StartsAt
	}
	return a.UpdatedAt
}

type eventKey struct {
	fingerprint model.Fingerprint
	start       int64
	rule        ruleKey
}

type snapshot struct {
	graphWindow
	data               []byte
	taken, used, retry time.Time
	pending            chan struct{}
}

type graphServer struct {
	alerts  alertLookup
	grafana *Grafana
	now     func() time.Time

	slots   chan struct{}
	mu      sync.Mutex
	entries map[eventKey]*snapshot
	size    int
}

func newGraphServer(alerts alertLookup, g *Grafana) *graphServer {
	return &graphServer{
		alerts: alerts, grafana: g, now: time.Now, slots: make(chan struct{}, 2),
		entries: make(map[eventKey]*snapshot),
	}
}

func (s *graphServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet || r.URL.RawQuery != "" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.NotFound(w, r)
		return
	}
	raw := r.PathValue("fingerprint")
	fp, err := model.ParseFingerprint(raw)
	if err != nil || fp.String() != raw {
		http.NotFound(w, r)
		return
	}
	a, err := s.alerts.Get(fp)
	if err != nil || a == nil || a.Fingerprint() != fp || r.PathValue("start") != strconv.FormatInt(a.StartsAt.UnixMilli(), 10)+".png" {
		http.NotFound(w, r)
		return
	}
	rule, ok := sourceRule(a)
	if !ok {
		http.NotFound(w, r)
		return
	}
	img, err := s.get(r.Context(), eventKey{fp, a.StartsAt.UnixMilli(), rule}, a)
	if err != nil {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "Graph unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Graph-From", strconv.FormatInt(img.from.UnixMilli(), 10))
	w.Header().Set("X-Graph-To", strconv.FormatInt(img.to.UnixMilli(), 10))
	w.Header().Set("X-Graph-Captured", strconv.FormatInt(img.taken.UnixMilli(), 10))
	w.Header().Set("Cache-Control", "private, max-age=60")
	_, _ = w.Write(img.data)
}

const (
	graphCacheBytes   = 32 << 20
	graphCacheEntries = 256
	graphMaxAge       = 24 * time.Hour
)

var errUnavailable = errors.New("graph unavailable")

// get coalesces identical requests, even when multiple alert groups, tabs or
// operators request the same event. Keep serving the last good image on errors.
func (s *graphServer) get(ctx context.Context, key eventKey, a *alert.Alert) (snapshot, error) {
	now := s.now()
	buffer := time.Duration(s.grafana.config.Buffer)
	refresh := time.Duration(s.grafana.config.Refresh)
	to := lastObservation(a, now).Add(buffer)
	s.mu.Lock()
	entry := s.entries[key]
	if entry == nil {
		s.evict(now, graphCacheEntries-1)
		if len(s.entries) >= graphCacheEntries {
			s.mu.Unlock()
			return snapshot{}, errUnavailable
		}
		entry = &snapshot{}
		s.entries[key] = entry
	}
	entry.used = now
	if pending := entry.pending; pending != nil {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return snapshot{}, ctx.Err()
		case <-pending:
			s.mu.Lock()
			defer s.mu.Unlock()
			return entry.result()
		}
	}
	// A firing alert can renew every minute. Advance at most once per
	// refresh interval. After the last observation, take one final picture
	// when the trailing buffer has filled, then freeze it.
	final := !to.After(now)
	complete := entry.to.Equal(to) && !entry.taken.Before(to)
	recent := len(entry.data) > 0 && now.Before(entry.taken.Add(refresh))
	if now.Before(entry.retry) || complete || (!final && recent) {
		defer s.mu.Unlock()
		return entry.result()
	}
	entry.pending = make(chan struct{})
	s.mu.Unlock()

	window := graphWindow{to: to}
	data, err := s.capture(ctx, key.rule, a.StartsAt, &window)

	s.mu.Lock()
	defer s.mu.Unlock()
	close(entry.pending)
	entry.pending = nil
	if err != nil {
		if errors.Is(err, context.Canceled) && len(entry.data) == 0 {
			delete(s.entries, key)
		} else {
			entry.retry = now.Add(time.Minute)
		}
	} else {
		s.size += len(data) - len(entry.data)
		entry.data = data
		entry.graphWindow = window
		entry.taken = now
		entry.retry = time.Time{}
	}
	s.evict(now, graphCacheEntries)
	return entry.result()
}

func (i *snapshot) result() (snapshot, error) {
	if len(i.data) == 0 {
		return snapshot{}, errUnavailable
	}
	return *i, nil
}

func (s *graphServer) capture(ctx context.Context, rule ruleKey, start time.Time, window *graphWindow) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	}
	period, err := s.grafana.period(ctx, rule, s.now())
	if err != nil {
		return nil, fmt.Errorf("read rule period: %w", err)
	}
	window.from = start.Add(-period).Add(-time.Duration(s.grafana.config.Buffer))
	return s.grafana.render(ctx, rule, *window)
}

// evict runs only with the mutex held. In-flight entries are never evicted.
func (s *graphServer) evict(now time.Time, capacity int) {
	for {
		var oldest eventKey
		var age time.Time
		for k, v := range s.entries {
			if v.pending == nil && (age.IsZero() || v.used.Before(age)) {
				oldest, age = k, v.used
			}
		}
		if age.IsZero() || (len(s.entries) <= capacity && s.size <= graphCacheBytes && now.Sub(age) < graphMaxAge) {
			return
		}
		s.size -= len(s.entries[oldest].data)
		delete(s.entries, oldest)
	}
}
