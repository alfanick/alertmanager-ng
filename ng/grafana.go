// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/common/model"
	"go.yaml.in/yaml/v2"

	"github.com/prometheus/alertmanager/alert"
)

type graphConfig struct {
	Prometheus string         `yaml:"prometheus_url"`
	URL        string         `yaml:"url"`
	Datasource string         `yaml:"datasource_uid"`
	Buffer     model.Duration `yaml:"buffer"`
	Refresh    model.Duration `yaml:"refresh_interval"`
	TokenFile  string         `yaml:"token_file"`
}

var datasourceUID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,40}$`)

func loadGraphConfig(filename string) (graphConfig, error) {
	config := graphConfig{Buffer: model.Duration(5 * time.Minute), Refresh: model.Duration(15 * time.Minute)}
	if filename == "" {
		return config, nil
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return config, fmt.Errorf("read Grafana configuration: %w", err)
	}
	if err := yaml.UnmarshalStrict(data, &config); err != nil {
		return config, errors.New("invalid Grafana configuration, check YAML fields and durations")
	}
	if config.URL != "" || config.Prometheus == "" || config.Datasource != "" || config.TokenFile != "" {
		config.URL, err = graphBaseURL(config.URL)
		if err != nil {
			return config, fmt.Errorf("Grafana url: %w", err)
		}
		if !datasourceUID.MatchString(config.Datasource) {
			return config, errors.New("invalid Grafana Prometheus datasource_uid")
		}
	}
	if config.Prometheus != "" {
		config.Prometheus, err = graphBaseURL(config.Prometheus)
		if err != nil {
			return config, fmt.Errorf("prometheus_url: %w", err)
		}
	}
	if time.Duration(config.Buffer) < time.Second || time.Duration(config.Buffer) > 24*time.Hour ||
		time.Duration(config.Refresh) < time.Minute || time.Duration(config.Refresh) > 24*time.Hour {
		return config, errors.New("Grafana buffer must be 1s to 24h and refresh_interval 1m to 24h")
	}
	if config.TokenFile != "" {
		if !filepath.IsAbs(config.TokenFile) {
			config.TokenFile = filepath.Join(filepath.Dir(filename), config.TokenFile)
		}
		if _, err := config.token(); err != nil {
			return config, err
		}
	}
	return config, nil
}

func graphBaseURL(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil {
		return "", errors.New("invalid base URL")
	}
	local := u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
	if u.Hostname() == "" || u.User != nil || strings.ContainsAny(value, "?#\\") || strings.HasSuffix(u.Host, ":") ||
		(u.Scheme != "https" && !local) {
		return "", errors.New("expected HTTPS base URL without credentials, query or fragment (HTTP is allowed on loopback)")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return "", errors.New("invalid port")
		}
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func (c graphConfig) token() (string, error) {
	data, err := os.ReadFile(c.TokenFile)
	token := strings.TrimSpace(string(data))
	if err != nil || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("Grafana token_file must contain one service account token")
	}
	return token, nil
}

// Grafana handles optional alert source links and snapshots.
// The only origin and data source used by the renderer come from the server
// configuration. Neither the browser nor an alert can supply an upstream URL.
type Grafana struct {
	config     graphConfig
	client     *http.Client
	ruleMu     sync.Mutex
	rules      map[ruleKey]time.Duration
	rulesUntil time.Time
}

func (g *Grafana) get(ctx context.Context, path string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.config.URL+path, nil)
	if err != nil {
		return nil, errors.New("invalid Grafana request")
	}
	token, err := g.config.token()
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := g.client.Do(req)
	if err != nil {
		return nil, errors.New("Grafana request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Grafana HTTP status %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errors.New("invalid Grafana response size")
	}
	return data, nil
}

type ruleKey struct{ name, expr string }

// Only use Prometheus generator links. Leave other senders' original links alone.
func sourceRule(a *alert.Alert) (ruleKey, bool) {
	u, err := url.Parse(a.GeneratorURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil ||
		(!strings.HasSuffix(u.Path, "/graph") && !strings.HasSuffix(u.Path, "/query")) {
		return ruleKey{}, false
	}
	values, err := url.ParseQuery(u.RawQuery)
	key := ruleKey{string(a.Labels[model.AlertNameLabel]), values.Get("g0.expr")}
	return key, err == nil && key.name != "" && len(values["g0.expr"]) == 1 && strings.TrimSpace(key.expr) != "" && len(key.expr) <= 8192
}

// Prometheus rules return durations and group intervals as seconds. A range
// selector also needs its history visible before the condition became true.
var lookback = regexp.MustCompile(`\[([0-9smhdwy]+)(?::[0-9smhdwy]*)?\]`)

func evaluationPeriod(expr string, hold, interval float64) time.Duration {
	var history time.Duration
	for _, match := range lookback.FindAllStringSubmatch(expr, -1) {
		if d, err := model.ParseDuration(match[1]); err == nil {
			history = max(history, time.Duration(d))
		}
	}
	return time.Duration((hold+interval)*float64(time.Second)) + history
}

// loadRules verifies the expression against the configured Prometheus data
// source before spending the service account's authority on a render.
func (g *Grafana) loadRules(ctx context.Context) (map[ruleKey]time.Duration, error) {
	data, err := g.get(ctx, "/api/datasources/proxy/uid/"+g.config.Datasource+"/api/v1/rules?type=alert", 16<<20)
	if err != nil {
		return nil, err
	}
	var response struct {
		Status string
		Data   struct {
			Groups []struct {
				Interval float64
				Rules    []struct {
					Name, Query, Type string
					Duration          float64
				}
			}
		}
	}
	if json.Unmarshal(data, &response) != nil || response.Status != "success" {
		return nil, errors.New("invalid Prometheus rule data")
	}
	periods := make(map[ruleKey]time.Duration)
	for _, group := range response.Data.Groups {
		for _, rule := range group.Rules {
			if rule.Type != "alerting" || rule.Duration < 0 || group.Interval <= 0 {
				continue
			}
			key := ruleKey{rule.Name, rule.Query}
			periods[key] = max(periods[key], evaluationPeriod(rule.Query, rule.Duration, group.Interval))
		}
	}
	return periods, nil
}

func (g *Grafana) period(ctx context.Context, key ruleKey, now time.Time) (time.Duration, error) {
	g.ruleMu.Lock()
	defer g.ruleMu.Unlock()
	if !now.Before(g.rulesUntil) {
		rules, err := g.loadRules(ctx)
		if err != nil {
			// A loss of connectivity must not turn a page of distinct
			// alerts into a stream of failing rules requests.
			if ctx.Err() == nil {
				g.rules = nil
				g.rulesUntil = now.Add(time.Minute)
			}
			return 0, err
		}
		g.rules = rules
		g.rulesUntil = now.Add(time.Minute)
	}
	period, ok := g.rules[key]
	if !ok || period <= 0 {
		return 0, errors.New("no matching alerting rule")
	}
	return period, nil
}

// SourceURL supplies the optional email link. Keep notification delivery
// independent of both Grafana availability and the image cache.
func (g *Grafana) SourceURL(a *alert.Alert) string {
	if g.config.URL == "" && g.config.Prometheus == "" {
		return ""
	}
	key, ok := sourceRule(a)
	if !ok {
		return ""
	}
	if g.config.URL == "" {
		u, _ := url.Parse(a.GeneratorURL)
		page := u.Path[strings.LastIndex(u.Path, "/"):]
		return g.config.Prometheus + (&url.URL{Path: page, RawQuery: u.RawQuery, Fragment: u.Fragment}).String()
	}
	buffer := time.Duration(g.config.Buffer)
	window := graphWindow{
		from: a.StartsAt.Add(-buffer),
		to:   lastObservation(a, time.Now()).Add(buffer),
	}
	params, err := g.explore(key, window)
	if err != nil {
		return ""
	}
	return g.config.URL + "/explore?" + params.Encode()
}

func (g *Grafana) explore(key ruleKey, window graphWindow) (url.Values, error) {
	uid := g.config.Datasource
	panes := map[string]any{"a": map[string]any{
		"datasource": uid,
		"queries": []map[string]any{{
			"refId": "A", "expr": key.expr, "range": true, "instant": false, "editorMode": "code",
			"datasource": map[string]string{"uid": uid, "type": "prometheus"},
		}},
		"range": map[string]string{
			"from": strconv.FormatInt(window.from.UnixMilli(), 10),
			"to":   strconv.FormatInt(window.to.UnixMilli(), 10),
		},
	}}
	payload, err := json.Marshal(panes)
	if err != nil {
		return nil, fmt.Errorf("encode Grafana panes: %w", err)
	}
	return url.Values{"schemaVersion": {"1"}, "panes": {string(payload)}}, nil
}

func (g *Grafana) render(ctx context.Context, key ruleKey, window graphWindow) ([]byte, error) {
	params, err := g.explore(key, window)
	if err != nil {
		return nil, err
	}
	// Use one image for all viewers, themes and screen sizes. Explore needs
	// polling because the dashboard-only render completion signal isn't sent.
	params.Set("forcePollingMode", "true")
	params.Set("theme", "light")
	params.Set("kiosk", "true")
	params.Set("width", "1040")
	params.Set("height", "1200")
	params.Set("scale", "1")
	data, err := g.get(ctx, "/render/explore?"+params.Encode(), 2<<20)
	if err != nil {
		return nil, err
	}
	return chartPNG(data)
}
