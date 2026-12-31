// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package ng

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/notify/chain"
)

const (
	privateOrigin = "https://alerts.example.org"
	operatorToken = "deliberately-fake-recovery-test-token"
)

type testJournal struct {
	previews, acks, recoveries int
	alerts                     []uint64
	err                        error
}

func (j *testJournal) Snapshot(context.Context) (chain.Status, error) {
	return chain.Status{PendingNotifications: 2, PendingAcknowledgements: 1}, j.err
}

func (j *testJournal) Preview(context.Context, string) (int, error) {
	j.previews++
	return 1, j.err
}

func (j *testJournal) Acknowledge(context.Context, string) (bool, error) {
	j.acks++
	return j.acks == 1, j.err
}

func (j *testJournal) AcknowledgeAlert(_ context.Context, fingerprint uint64) (int, error) {
	j.alerts = append(j.alerts, fingerprint)
	return 1, j.err
}

func (j *testJournal) Recover(_ context.Context, name string) error {
	j.recoveries++
	if name != "email" {
		return sql.ErrNoRows
	}
	return j.err
}

func serve(h http.Handler, method, path, body string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebRegistration(t *testing.T) {
	t.Parallel()
	tokenFile := filepath.Join(t.TempDir(), "recovery")
	reg := prometheus.NewRegistry()
	mux := http.NewServeMux()
	store, err := chain.Open(":memory:", nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	for _, bad := range []string{
		"http://alerts.example.org", "/relative", "https://:443", "https://user:secret@example.org",
		privateOrigin + "?", "https://example.org#", "https://example.org:0", "https://example.org:99999", privateOrigin + "?debug=1",
	} {
		require.Error(t, Register(mux, reg, "/", bad, "", "", store), bad)
	}
	require.Error(t, Register(mux, reg, "/", "", tokenFile, "", store))
	for _, bad := range []string{"too-short", operatorToken + "\nmore"} {
		require.NoError(t, os.WriteFile(tokenFile, []byte(bad), 0o600))
		require.Error(t, Register(mux, reg, "/", "", tokenFile, "", store))
	}
	require.NoError(t, os.WriteFile(tokenFile, []byte(operatorToken+"\n"), 0o600))
	require.Error(t, Register(mux, reg, "/", "", tokenFile, tokenFile, store), "both tokens are equal")
	require.NoError(t, Register(mux, reg, "/prefix/", "https://ALERTS.example.org:443/prefix", tokenFile, "", store))
	metrics, err := reg.Gather()
	require.NoError(t, err)
	require.Len(t, metrics, 1)
	require.Equal(t, "alertmanager_ng_build_info", metrics[0].GetName())
	require.Equal(t, http.StatusNotFound, serve(mux, "GET", "/ng/api/status", "").Code)
	for _, path := range []string{"delivery", "ack", "delivery.js", "delivery.css", "assets/icons/bell.svg", "assets/tokens.css", "assets/appearance.js", "assets/shell.js", "assets/shell.css", "api/status"} {
		w := serve(mux, "GET", "/prefix/ng/"+path, "")
		require.Equal(t, http.StatusOK, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Equal(t, "no-referrer", w.Header().Get("Referrer-Policy"))
		require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
		require.Equal(t, "same-origin", w.Header().Get("Cross-Origin-Resource-Policy"))
		require.Contains(t, w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'")
		require.NotContains(t, w.Header().Get("Content-Security-Policy"), "unsafe-inline")
		require.NotEmpty(t, w.Body.Bytes())
		require.NotContains(t, w.Body.String(), operatorToken)
		require.NotContains(t, w.Body.String(), "@VERSION@")
		if path == "api/status" {
			require.JSONEq(t, `{"receivers":[],"history":[],"pending_notifications":0,"pending_acknowledgements":0}`, w.Body.String())
		}
	}
	for _, path := range []string{"assets/", "assets/icons/", "assets/unknown.css", "assets/delivery.js"} {
		require.Equal(t, http.StatusNotFound, serve(mux, "GET", "/prefix/ng/"+path, "").Code)
	}
	body := fmt.Sprintf(`{"token":%q}`, base64.RawURLEncoding.EncodeToString(make([]byte, 32)))
	w := serve(mux, "POST", "/prefix/ng/api/preview", body, "Content-Type", "application/json", "Origin", privateOrigin)
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"count":0}`, w.Body.String())
	w = serve(mux, "POST", "/prefix/ng/api/recover", `{"receiver":"unknown"}`, "Content-Type", "application/json", "X-NG-Recovery", operatorToken)
	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestWebConfirmationRequiresExplicitPost(t *testing.T) {
	t.Parallel()
	j := &testJournal{}
	h := server{store: j, origin: privateOrigin, admin: operatorToken}
	token := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	body := fmt.Sprintf(`{"token":%q}`, token)
	post := func(path, payload string, origins ...string) *httptest.ResponseRecorder {
		headers := []string{"Content-Type", "application/json"}
		for _, o := range origins {
			headers = append(headers, "Origin", o)
		}
		return serve(h, "POST", path, payload, headers...)
	}
	require.Equal(t, http.StatusOK, serve(h, "GET", "/ack", "").Code)
	for _, path := range []string{"/api/ack", "/api/preview"} {
		require.Equal(t, http.StatusNotFound, serve(h, "GET", path, body).Code)
		require.Equal(t, http.StatusUnsupportedMediaType, serve(h, "POST", path, body, "Content-Type", "text/plain", "Origin", privateOrigin).Code)
		for _, origins := range [][]string{nil, {"null"}, {privateOrigin + ".invalid"}, {privateOrigin, privateOrigin}} {
			require.Equal(t, http.StatusForbidden, post(path, body, origins...).Code)
		}
		for _, bad := range []string{"", "null", "{}", `{"token":"short"}`, `{"token":"bad","extra":1}`, body + "{}", body + strings.Repeat(" ", 4096), fmt.Sprintf(`{"token":"%s","receiver":"email"}`, token)} {
			require.Equal(t, http.StatusBadRequest, post(path, bad, privateOrigin).Code)
		}
	}
	require.Zero(t, j.previews)
	require.Zero(t, j.acks)
	require.JSONEq(t, `{"count":1}`, post("/api/preview", body, privateOrigin).Body.String())
	require.Equal(t, 1, j.previews)
	require.Zero(t, j.acks)
	require.JSONEq(t, `{"acknowledged":true}`, post("/api/ack", body, privateOrigin).Body.String())
	require.JSONEq(t, `{"acknowledged":false}`, post("/api/ack", body, privateOrigin).Body.String())
	require.Equal(t, 2, j.acks)
	require.Zero(t, j.recoveries)
	h.origin = ""
	require.Equal(t, http.StatusForbidden, post("/api/ack", body, privateOrigin).Code)
}

func TestWebRecoveryRequiresOperatorCredential(t *testing.T) {
	t.Parallel()
	j := &testJournal{}
	h := server{store: j, origin: privateOrigin}
	const body = `{"receiver":"email"}`
	post := func(payload, key string, additional ...string) *httptest.ResponseRecorder {
		headers := []string{"Content-Type", "application/json", "X-NG-Recovery", key}
		return serve(h, "POST", "/api/recover", payload, append(headers, additional...)...)
	}
	require.Equal(t, http.StatusForbidden, post(body, operatorToken).Code)
	h.admin = operatorToken
	require.Equal(t, http.StatusNotFound, serve(h, "GET", "/api/recover", body, "X-NG-Recovery", operatorToken).Code)
	require.Equal(t, http.StatusForbidden, post(body, "").Code)
	require.Equal(t, http.StatusForbidden, post(body, "wrong").Code)
	require.Equal(t, http.StatusForbidden, post(body, operatorToken, "Origin", privateOrigin).Code)
	require.Equal(t, http.StatusForbidden, post(body, operatorToken, "Origin", "").Code)
	require.Equal(t, http.StatusForbidden, post(body, operatorToken, "X-NG-Recovery", "duplicate").Code)
	require.Equal(t, http.StatusBadRequest, post("{}", operatorToken).Code)
	require.Zero(t, j.recoveries)
	require.Equal(t, http.StatusNotFound, post(`{"receiver":"missing"}`, operatorToken).Code)
	require.JSONEq(t, `{"recovered":true}`, post(body, operatorToken).Body.String())
	require.Equal(t, 2, j.recoveries)
	require.Zero(t, j.acks)
}

func TestWebAlertAcknowledgementRequiresDeviceCredential(t *testing.T) {
	t.Parallel()
	const deviceToken = "deliberately-fake-device-test-token"
	j := &testJournal{}
	h := server{store: j, origin: privateOrigin, admin: operatorToken}
	const body = `{"fingerprint":"00ff00000000abcd"}`
	post := func(payload, key string, additional ...string) *httptest.ResponseRecorder {
		headers := []string{"Content-Type", "application/json", "X-NG-Acknowledge", key}
		return serve(h, "POST", "/api/ack-alert", payload, append(headers, additional...)...)
	}
	require.Equal(t, http.StatusForbidden, post(body, deviceToken).Code)
	require.Equal(t, http.StatusForbidden, post(body, "").Code)
	h.device = deviceToken
	require.Equal(t, http.StatusNotFound, serve(h, "GET", "/api/ack-alert", body, "X-NG-Acknowledge", deviceToken).Code)
	require.Equal(t, http.StatusForbidden, post(body, "wrong").Code)
	require.Equal(t, http.StatusForbidden, post(body, operatorToken).Code)
	require.Equal(t, http.StatusForbidden, post(body, deviceToken, "Origin", privateOrigin).Code)
	require.Equal(t, http.StatusForbidden, post(body, deviceToken, "X-NG-Acknowledge", deviceToken).Code)
	require.Equal(t, http.StatusForbidden, serve(h, "POST", "/api/recover", `{"receiver":"email"}`, "Content-Type", "application/json", "X-NG-Recovery", deviceToken).Code)
	for _, bad := range []string{`{}`, `{"fingerprint":"abc"}`, `{"fingerprint":"00ff00000000abc*"}`, `{"fingerprint":"+0ff00000000abcd"}`, `{"fingerprint":"00ff00000000abcd","receiver":"email"}`} {
		require.Equal(t, http.StatusBadRequest, post(bad, deviceToken).Code, bad)
	}
	require.Empty(t, j.alerts)
	require.JSONEq(t, `{"acknowledged":1}`, post(body, deviceToken).Body.String())
	require.Equal(t, []uint64{0x00ff00000000abcd}, j.alerts)
	require.Zero(t, j.acks)
	require.Zero(t, j.recoveries)
}

func TestWebRedactsInternalErrors(t *testing.T) {
	t.Parallel()
	h := server{}
	require.Equal(t, http.StatusServiceUnavailable, serve(h, "GET", "/api/status", "").Code)
	h.store = &testJournal{err: errors.New("private-path")}
	w := serve(h, "GET", "/api/status", "")
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.NotContains(t, w.Body.String(), "private-path")
}
