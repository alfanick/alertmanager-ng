// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
	"github.com/prometheus/alertmanager/cluster"
	"github.com/prometheus/alertmanager/config"
	"github.com/prometheus/alertmanager/notify/chain"
)

func deliveryReloader(t *testing.T) *reloader {
	t.Helper()
	r := newTestReloader(t)
	store, err := chain.Open(filepath.Join(t.TempDir(), "delivery.sqlite"), prometheus.NewRegistry())
	require.NoError(t, err)
	r.ngStore = store
	t.Cleanup(func() {
		require.NoError(t, r.stop())
		require.NoError(t, store.Close())
	})
	return r
}

const webhookChain = `
route:
  receiver: page
  group_wait: 0s
  group_interval: 1s
  group_by: [alertname]
receivers:
- name: page
  delivery_backoff: {initial_interval: 2s, jitter: 0}
  chain:
    acknowledgement: {required: true}
    steps: [{receiver: first}, {receiver: second}]
- name: first
  webhook_configs: [{url: '%s/primary'}]
- name: second
  webhook_configs: [{url: '%s/backup'}]
`

func TestDeliveryReloadGuard(t *testing.T) {
	r := deliveryReloader(t)
	require.NoError(t, r.reload(mustConfig(t)))
	running := r.dispatcher.Load()
	conf, err := config.Load(fmt.Sprintf(webhookChain, "https://example.org", "https://example.org"))
	require.NoError(t, err)
	r.peer = &cluster.Peer{}
	require.ErrorContains(t, r.reload(conf), "single-instance")
	r.peer = nil
	for _, base := range []string{"", "http://internal.example.org", "https://user:pwd@example.org", "https://example.org/#other"} {
		r.ngBaseURL = base
		require.ErrorContains(t, r.reload(conf), "--ng.ack-base-url")
		require.Same(t, running, r.dispatcher.Load())
	}
	r.ngBaseURL = "https://internal.example.org/"
	require.NoError(t, r.reload(conf))
	require.NotSame(t, running, r.dispatcher.Load())
}

func sendDeliveryAlert(t *testing.T, r *reloader, name string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, r.alerts.Put(t.Context(), alert.New(model.Alert{
		Labels:   model.LabelSet{"alertname": model.LabelValue(name)},
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour),
	}, now, false)))
}

func TestDeliveryReloadChain(t *testing.T) {
	var first, second atomic.Int64
	var leaked atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		if strings.Contains(string(body), "ng/ack") || strings.Contains(string(body), "AckURL") {
			leaked.Store(true)
		}
		if req.URL.Path == "/primary" {
			first.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
		} else {
			second.Add(1)
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(server.Close)
	conf, err := config.Load(fmt.Sprintf(webhookChain, server.URL, server.URL))
	require.NoError(t, err)
	r := deliveryReloader(t)
	r.ngBaseURL = "https://internal.example.org"
	require.NoError(t, r.reload(conf))
	sendDeliveryAlert(t, r, "One")
	require.Eventually(t, func() bool {
		state, err := r.ngStore.Snapshot(t.Context())
		return err == nil && state.PendingAcknowledgements == 1
	}, 5*time.Second, 20*time.Millisecond)
	state, err := r.ngStore.Snapshot(t.Context())
	require.NoError(t, err)
	require.Len(t, state.Receivers, 2)
	require.Equal(t, "first", state.Receivers[0].Receiver)
	require.NotNil(t, state.Receivers[0].NextRetry)
	require.True(t, state.Receivers[0].NextRetry.After(time.Now().Add(100*time.Second)))
	// Rebuild the pipeline. A new group skips the rate-limited leaf, while
	// replay of the original group must not deliver the backup again.
	require.NoError(t, r.reload(conf))
	sendDeliveryAlert(t, r, "Two")
	require.Eventually(t, func() bool {
		state, err := r.ngStore.Snapshot(t.Context())
		return err == nil && state.PendingAcknowledgements == 2
	}, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, int64(1), first.Load())
	require.Equal(t, int64(2), second.Load())
	require.False(t, leaked.Load())
}

func TestDeliveryStandaloneFanout(t *testing.T) {
	var first, second atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/first" {
			first.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		} else {
			second.Add(1)
		}
	}))
	t.Cleanup(server.Close)
	conf, err := config.Load(fmt.Sprintf(`
global: {delivery_backoff: {initial_interval: 30s}}
route: {receiver: regular, group_wait: 0s, group_interval: 1s}
receivers:
- name: regular
  webhook_configs: [{url: '%s/first'}, {url: '%s/second'}]
`, server.URL, server.URL))
	require.NoError(t, err)
	r := deliveryReloader(t)
	require.NoError(t, r.reload(conf))
	sendDeliveryAlert(t, r, "Example")
	require.Eventually(t, func() bool {
		state, err := r.ngStore.Snapshot(t.Context())
		return err == nil && len(state.Receivers) == 2 && state.PendingNotifications == 1
	}, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, int64(1), first.Load())
	require.Equal(t, int64(1), second.Load())
}

func TestDeliveryOptionalRouteRepeat(t *testing.T) {
	var repeated, once atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/repeat" {
			repeated.Add(1)
		} else {
			once.Add(1)
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(server.Close)
	conf, err := config.Load(fmt.Sprintf(`
route:
  receiver: once
  group_wait: 0s
  group_interval: 100ms
  repeat_interval: 250ms
  routes:
  - receiver: repeat
    matchers: ['alertname="Repeat"']
receivers:
- name: once
  chain:
    steps: [{receiver: one}]
- name: repeat
  chain:
    repeat_ordinary: true
    steps: [{receiver: two}]
- name: one
  webhook_configs: [{url: '%s/once'}]
- name: two
  webhook_configs: [{url: '%s/repeat'}]
`, server.URL, server.URL))
	require.NoError(t, err)
	r := deliveryReloader(t)
	require.NoError(t, r.reload(conf))
	sendDeliveryAlert(t, r, "Once")
	sendDeliveryAlert(t, r, "Repeat")
	require.Eventually(t, func() bool { return repeated.Load() >= 2 && once.Load() >= 1 }, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, int64(1), once.Load())
}
