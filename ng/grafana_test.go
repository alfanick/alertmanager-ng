// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
	"github.com/prometheus/alertmanager/template"
)

const sampleExpression = `rate(errors_total{job="a+b & c"}[5m]) > 0.1`

func configFile(t *testing.T, data string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "grafana.yml")
	require.NoError(t, os.WriteFile(filename, []byte(data), 0o600))
	return filename
}

func TestGraphConfig(t *testing.T) {
	t.Parallel()
	c, err := loadGraphConfig("")
	require.NoError(t, err)
	require.Empty(t, c.URL)
	require.Equal(t, 5*time.Minute, time.Duration(c.Buffer))
	require.Equal(t, 15*time.Minute, time.Duration(c.Refresh))
	const minimal = "url: https://grafana.example.org/charts/\ndatasource_uid: prom-A_1\n"
	filename := configFile(t, minimal+"buffer: 30s\nrefresh_interval: 1h\ntoken_file: viewer\n")
	tokenPath := filepath.Join(filepath.Dir(filename), "viewer")
	for _, data := range []string{"", " ", "line1\nline2", "words words"} {
		require.NoError(t, os.WriteFile(tokenPath, []byte(data), 0o600))
		_, err = loadGraphConfig(filename)
		require.Error(t, err)
	}
	require.NoError(t, os.WriteFile(tokenPath, []byte("test-only\n"), 0o600))
	c, err = loadGraphConfig(filename)
	require.NoError(t, err)
	require.Equal(t, "https://grafana.example.org/charts", c.URL)
	require.Equal(t, tokenPath, c.TokenFile)
	require.Equal(t, 30*time.Second, time.Duration(c.Buffer))
	require.Equal(t, time.Hour, time.Duration(c.Refresh))
	c, err = loadGraphConfig(configFile(t, "prometheus_url: https://prometheus.example.org/metrics/"))
	require.NoError(t, err)
	require.Empty(t, c.URL)
	require.Equal(t, "https://prometheus.example.org/metrics", c.Prometheus)
	for _, bad := range []string{
		"", "url: https://grafana.example.org", "datasource_uid: test",
		"prometheus_url: https://prometheus.example.org\ntoken_file: viewer",
		strings.ReplaceAll(minimal, "prom-A_1", "../unsafe"), minimal + "token_file: missing",
		minimal + "token: dont-disclose", minimal + "buffer: 0s", minimal + "buffer: 1y",
		minimal + "refresh_interval: 59s", minimal + "refresh_interval: 25h",
		minimal + "prometheus_url: ftp://example.com", minimal + "url: https://example.org",
	} {
		_, err := loadGraphConfig(configFile(t, bad))
		require.Error(t, err, "%q", bad)
		require.NotContains(t, err.Error(), "dont-disclose")
	}
	for _, base := range []string{"http://127.0.0.1:8000", "http://localhost", "http://[::1]:3030/grafana", "https://example.com/g"} {
		_, err := graphBaseURL(base)
		require.NoError(t, err)
	}
	for _, base := range []string{
		"//host", "http://untrusted", "https://u:p@host", "https://host/path?token=a", "https://host#",
		"https://host:99999", "https://host:0", "https://host:", "file:///tmp/x", "javascript:void(0)", `https://host\unsafe`,
	} {
		_, err := graphBaseURL(base)
		require.Error(t, err, "%q", base)
	}
}

func graphAlert(now time.Time) *alert.Alert {
	return alert.New(model.Alert{
		Labels:       model.LabelSet{model.AlertNameLabel: "High", "instance": "api"},
		GeneratorURL: "http://container.invalid:9090/prometheus/graph?g0.tab=1&g0.expr=" + url.QueryEscape(sampleExpression),
		StartsAt:     now.Add(-time.Hour),
		EndsAt:       now.Add(4 * time.Minute),
	}, now, false)
}

func TestSourceRule(t *testing.T) {
	t.Parallel()
	a := graphAlert(time.Now())
	key, ok := sourceRule(a)
	require.True(t, ok)
	require.Equal(t, ruleKey{"High", sampleExpression}, key)
	a.GeneratorURL = strings.ReplaceAll(a.GeneratorURL, "/graph?", "/query?")
	_, ok = sourceRule(a)
	require.True(t, ok)
	for _, bad := range []string{
		a.GeneratorURL + "&g0.expr=other", "https://example.org/graph?g0.expr=%xx", "http://host/graph?g0.expr=+",
		"javascript:example", "//host/query?g0.expr=1", "https://user@host/graph?g0.expr=1", "https://host/other?g0.expr=1",
		"https://host/graph?g0.expr=" + strings.Repeat("x", 8193),
	} {
		a.GeneratorURL = bad
		_, ok = sourceRule(a)
		require.False(t, ok, "%q", bad)
	}
	require.Equal(t, 24*time.Hour+135*time.Second, evaluationPeriod("sum(rate(a[5m]))[1d:15m]", 120, 15))
	require.Equal(t, 15*time.Second, evaluationPeriod("up == 0", 0, 15))
}

func TestGrafanaNeverFollowsRedirects(t *testing.T) {
	t.Parallel()
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		followed.Store(true)
	}))
	defer target.Close()
	source := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	defer source.Close()
	filename := configFile(t, fmt.Sprintf("url: %s\ndatasource_uid: synthetic\ntoken_file: viewer\n", source.URL))
	require.NoError(t, os.WriteFile(filepath.Join(filepath.Dir(filename), "viewer"), []byte("test-only"), 0o600))
	mux := http.NewServeMux()
	a := graphAlert(time.Now())
	g, err := NewGrafana(filename)
	require.NoError(t, err)
	g.Register(mux, "", testLookup{a})
	path := fmt.Sprintf("/ng/api/grafana/%s/%d.png", a.Fingerprint(), a.StartsAt.UnixMilli())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.False(t, followed.Load())
	require.NotContains(t, w.Body.String(), "test-only")
	require.NotContains(t, w.Body.String(), source.URL)
}

// Configured templates can use a public link while API payloads retain the
// original generator. No network access is needed to prepare the message.
func TestGraphNotificationLinks(t *testing.T) {
	t.Parallel()
	a := graphAlert(time.Now())
	g, err := NewGrafana("")
	require.NoError(t, err)
	require.Empty(t, g.SourceURL(a))
	g.config.Prometheus = "https://prometheus.example.org/metrics"
	require.Equal(t, g.config.Prometheus+"/graph?g0.tab=1&g0.expr="+url.QueryEscape(sampleExpression), g.SourceURL(a))
	g.config.URL, g.config.Datasource = "https://grafana.example.org/charts", "synthetic"
	tmpl, err := template.FromGlobs(nil)
	require.NoError(t, err)
	tmpl.ExternalURL = &url.URL{Scheme: "https", Host: "alerts.example.org"}
	tmpl.SourceURL = g.SourceURL
	data := tmpl.Data("receiver", nil, nil, "", a)
	link, err := url.Parse(data.Alerts[0].SourceURL)
	require.NoError(t, err)
	require.Equal(t, "grafana.example.org", link.Host)
	require.Equal(t, "/charts/explore", link.Path)
	require.Contains(t, link.Query().Get("panes"), "synthetic")
	body, err := tmpl.ExecuteHTMLString(`{{ template "email.default.html" . }}`, data)
	require.NoError(t, err)
	require.Contains(t, body, "https://grafana.example.org/charts/explore?")
	require.NotContains(t, body, "container.invalid")
	payload, err := json.Marshal(data)
	require.NoError(t, err)
	require.Contains(t, string(payload), "container.invalid")
	require.NotContains(t, string(payload), "grafana.example.org")
	a.GeneratorURL = "https://other.example.org/dashboard"
	require.Empty(t, g.SourceURL(a))
}
