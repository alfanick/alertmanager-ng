// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
)

type testLookup struct{ current *alert.Alert }

func (l testLookup) Get(model.Fingerprint) (*alert.Alert, error) {
	return l.current, nil
}

type renderFixture struct {
	mux            *http.ServeMux
	now            time.Time
	current        *alert.Alert
	server         *graphServer
	rules, renders atomic.Int32
	unavailable    atomic.Bool
	lastPane       atomic.Value
}

func newRenderFixture(t *testing.T) *renderFixture {
	t.Helper()
	f := &renderFixture{mux: http.NewServeMux(), now: time.Unix(1800000000, 0).UTC()}
	f.current = graphAlert(f.now)
	png := exploreCapture(t, 22)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-only" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected Grafana request headers or method")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/charts/api/datasources/proxy/uid/test/api/v1/rules":
			if r.URL.RawQuery != "type=alert" {
				t.Errorf("unexpected rules query")
			}
			f.rules.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"status":"success","data":{"groups":[{"interval":15,"rules":[{"name":"High","type":"alerting","query":%q,"duration":120}]}]}}`, sampleExpression)
		case "/charts/render/explore":
			f.renders.Add(1)
			if f.unavailable.Load() {
				http.Error(w, "untrusted upstream error", http.StatusBadGateway)
				return
			}
			values := r.URL.Query()
			if values.Get("schemaVersion") != "1" || values.Get("forcePollingMode") != "true" || values.Get("theme") != "light" {
				t.Errorf("incorrect rendering options")
			}
			f.lastPane.Store(values.Get("panes"))
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(png)
		default:
			t.Errorf("unexpected upstream path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)
	filename := configFile(t, fmt.Sprintf("url: %s/charts\ndatasource_uid: test\nprometheus_url: https://prometheus.example.org\ntoken_file: private-viewer\n", upstream.URL))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(filename), "private-viewer"), []byte("test-only\n"), 0o600))
	g, err := NewGrafana(filename)
	require.NoError(t, err)
	g.Register(f.mux, "/ops/", testLookup{f.current})
	handler, _ := f.mux.Handler(httptest.NewRequest(http.MethodGet, f.path(), nil))
	f.server = handler.(*graphServer)
	f.server.now = func() time.Time { return f.now }
	return f
}

func (f *renderFixture) path() string {
	return fmt.Sprintf("/ops/ng/api/grafana/%s/%d.png", f.current.Fingerprint(), f.current.StartsAt.UnixMilli())
}

func (f *renderFixture) get() *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, f.path(), nil)
	r.Header.Set("Authorization", "Bearer browser")
	r.Header.Set("Cookie", "private=browser")
	f.mux.ServeHTTP(w, r)
	return w
}

func TestGraphAccess(t *testing.T) {
	t.Parallel()
	f := newRenderFixture(t)
	const base = "/ops/ng/api/grafana"
	w := httptest.NewRecorder()
	f.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, base, nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.NotContains(t, w.Body.String(), "test-only")
	require.NotContains(t, w.Body.String(), "private-viewer")
	require.NotContains(t, w.Body.String(), "token")
	var settings map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &settings))
	require.Equal(t, true, settings["images"])
	require.Equal(t, "test", settings["uid"])
	require.Equal(t, "https://prometheus.example.org", settings["prometheus"])
	require.Equal(t, float64(300000), settings["buffer"])
	for _, bad := range []struct{ method, path, site string }{
		{http.MethodPost, f.path(), ""},
		{http.MethodHead, f.path(), ""},
		{http.MethodGet, f.path(), "cross-site"},
		{http.MethodGet, f.path() + "?expr=1", ""},
		{http.MethodGet, f.path() + ".png", ""},
		{http.MethodGet, base + "/invalid/0.png", ""},
		{http.MethodGet, base + "/0000000000000000/0.png", ""},
	} {
		w = httptest.NewRecorder()
		r := httptest.NewRequest(bad.method, bad.path, nil)
		r.Header.Set("Sec-Fetch-Site", bad.site)
		f.mux.ServeHTTP(w, r)
		require.GreaterOrEqual(t, w.Code, 400)
	}
	require.Zero(t, f.rules.Load())
	mux := http.NewServeMux()
	g, err := NewGrafana("")
	require.NoError(t, err)
	g.Register(mux, "/ops", testLookup{})
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, f.path(), nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	f.current.GeneratorURL = "https://example.org/graph?g0.expr=unregistered"
	w = f.get()
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Equal(t, "60", w.Header().Get("Retry-After"))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, int32(1), f.rules.Load())
	require.Zero(t, f.renders.Load())
}

func TestSnapshotWindowAndCaching(t *testing.T) {
	t.Parallel()
	f := newRenderFixture(t)
	w := f.get()
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))
	require.Equal(t, "private, max-age=60", w.Header().Get("Cache-Control"))
	require.Equal(t, "same-origin", w.Header().Get("Cross-Origin-Resource-Policy"))
	// Before = 5m buffer + 2m pending + 15s evaluation + 5m range selector.
	from := strconv.FormatInt(f.current.StartsAt.Add(-735*time.Second).UnixMilli(), 10)
	to := strconv.FormatInt(f.now.Add(5*time.Minute).UnixMilli(), 10)
	require.Equal(t, from, w.Header().Get("X-Graph-From"))
	require.Equal(t, to, w.Header().Get("X-Graph-To"))
	require.JSONEq(t, fmt.Sprintf(`{"a":{"datasource":"test","queries":[{"refId":"A","expr":%q,"range":true,"instant":false,"editorMode":"code","datasource":{"uid":"test","type":"prometheus"}}],"range":{"from":%q,"to":%q}}}`, sampleExpression, from, to), f.lastPane.Load().(string))
	for range 14 {
		f.now = f.now.Add(time.Minute)
		f.current.UpdatedAt = f.now
		f.current.EndsAt = f.now.Add(4 * time.Minute)
		require.Equal(t, to, f.get().Header().Get("X-Graph-To"))
	}
	require.Equal(t, int32(1), f.renders.Load())
	f.now = f.now.Add(time.Minute)
	f.current.UpdatedAt = f.now
	require.NotEqual(t, to, f.get().Header().Get("X-Graph-To"))
	require.Equal(t, int32(2), f.renders.Load())
	f.now = f.now.Add(time.Minute)
	f.current.EndsAt = f.now
	f.current.UpdatedAt = f.now.Add(-time.Minute)
	f.now = f.now.Add(5 * time.Minute)
	final := f.get()
	require.Equal(t, strconv.FormatInt(f.now.UnixMilli(), 10), final.Header().Get("X-Graph-To"))
	f.now = f.now.Add(time.Hour)
	require.Equal(t, final.Header().Get("X-Graph-Captured"), f.get().Header().Get("X-Graph-Captured"))
	require.Equal(t, int32(3), f.renders.Load())
	// A later occurrence with identical labels must get its own image.
	old := f.path()
	f.current.StartsAt, f.current.UpdatedAt, f.current.EndsAt = f.now, f.now, f.now.Add(time.Minute)
	w = httptest.NewRecorder()
	f.mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, old, nil))
	require.Equal(t, http.StatusNotFound, w.Code)
	require.Equal(t, http.StatusOK, f.get().Code)
	require.Equal(t, int32(4), f.renders.Load())
}

func TestSnapshotCoalescingAndOutage(t *testing.T) {
	t.Parallel()
	f := newRenderFixture(t)
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			if f.get().Code != http.StatusOK {
				t.Error("failed concurrent snapshot")
			}
		})
	}
	wg.Wait()
	require.Equal(t, int32(1), f.rules.Load())
	require.Equal(t, int32(1), f.renders.Load())
	first := f.get()
	f.unavailable.Store(true)
	f.now = f.now.Add(time.Hour)
	f.current.UpdatedAt, f.current.EndsAt = f.now, f.now.Add(time.Minute)
	for range 5 {
		w := f.get()
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, first.Body.Bytes(), w.Body.Bytes())
		require.Equal(t, first.Header().Get("X-Graph-Captured"), w.Header().Get("X-Graph-Captured"))
	}
	require.Equal(t, int32(2), f.renders.Load())
	f.unavailable.Store(false)
	f.now = f.now.Add(time.Minute)
	require.NotEqual(t, first.Header().Get("X-Graph-Captured"), f.get().Header().Get("X-Graph-Captured"))
	require.Equal(t, int32(3), f.renders.Load())
}

func TestSnapshotBounds(t *testing.T) {
	t.Parallel()
	now := time.Now()
	s := newGraphServer(nil, nil)
	for i := range graphCacheEntries + 1 {
		s.entries[eventKey{start: int64(i)}] = &snapshot{used: now.Add(time.Duration(i) * time.Second)}
	}
	s.entries[eventKey{}].pending = make(chan struct{})
	s.evict(now, graphCacheEntries)
	require.Len(t, s.entries, graphCacheEntries)
	require.Contains(t, s.entries, eventKey{})
	require.NotContains(t, s.entries, eventKey{start: 1})
	s.entries[eventKey{}].pending = nil
	s.entries[eventKey{}].data = []byte{1, 2}
	s.size = graphCacheBytes + 1
	s.evict(now, graphCacheEntries)
	require.NotContains(t, s.entries, eventKey{})
	require.Less(t, s.size, graphCacheBytes)
	s.evict(now.Add(2*graphMaxAge), graphCacheEntries)
	require.Empty(t, s.entries)
}
