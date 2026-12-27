// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const chainYAML = `
global:
  delivery_backoff: {initial_interval: 10s, multiplier: 3}
route: {receiver: page}
receivers:
  - name: page
    delivery_backoff: {jitter: 0, max_interval: 30m}
    chain:
      acknowledgement: {required: true}
      steps:
        - receiver: app
        - receiver: mail
          timeout: 8s
  - name: app
    pushover_configs: [{user_key: alice, token: private-app}]
  - name: mail
    delivery_backoff: {initial_interval: 15s, respect_retry_after: false}
    email_configs:
      - to: alice@example.org
        from: alerts@example.org
        smarthost: localhost:2525
        send_resolved: true
`

func TestDeliveryConfiguration(t *testing.T) {
	t.Parallel()
	c, err := Load(chainYAML)
	require.NoError(t, err)
	require.True(t, c.UsesPersistentDelivery())
	page := c.Receivers[0]
	require.Equal(t, 5*time.Second, time.Duration(page.Chain.Steps[0].Timeout))
	require.Equal(t, 8*time.Second, time.Duration(page.Chain.Steps[1].Timeout))
	require.Equal(t, time.Hour, time.Duration(page.Chain.Acknowledgement.RepeatInterval))
	require.Equal(t, BackoffPolicy{Enabled: true, InitialInterval: 15 * time.Second, MaxInterval: 30 * time.Minute, Multiplier: 3, Jitter: 0}, EffectiveBackoff(true, c.Global.DeliveryBackoff, page.DeliveryBackoff, c.Receivers[2].DeliveryBackoff))
	require.NotContains(t, c.String(), "private-app")
	require.Equal(t, BackoffPolicy{Enabled: true, InitialInterval: 30 * time.Second, MaxInterval: time.Hour, Multiplier: 2, Jitter: 0.1, RespectRetryAfter: true}, EffectiveBackoff(true))
	for _, tc := range []struct {
		global, receiver string
		want             bool
	}{
		{"", "", false},
		{"", "delivery_backoff: {}", true},
		{"delivery_backoff: {}", "", true},
		{"delivery_backoff: {}", "delivery_backoff: {enabled: false}", false},
	} {
		standard, err := Load(fmt.Sprintf("global:\n  %s\nroute: {receiver: normal}\nreceivers:\n  - name: normal\n    %s\n    webhook_configs: [{url: 'http://localhost:23192'}]\n", tc.global, tc.receiver))
		require.NoError(t, err)
		require.Equal(t, tc.want, standard.UsesPersistentDelivery())
	}
}

func TestDeliveryValidation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ old, replacement, want string }{
		{"receiver: app", "receiver: page", "cannot reference another chain"},
		{"receiver: mail", "receiver: app", "repeats receiver"},
		{"receiver: mail", "receiver: absent", "undefined receiver"},
		{"send_resolved: true", "send_resolved: false", "agree on send_resolved"},
		{"timeout: 8s", "timeout: 0s", "timeout must be positive"},
		{"acknowledgement: {required: true}", "repeat_ordinary: true\n      acknowledgement: {required: true}", "cannot combine repeat_ordinary"},
		{"required: true", "required: true, repeat_interval: 0s", "repeat_interval must be positive"},
		{"initial_interval: 10s", "initial_interval: 0s", "initial_interval must be positive"},
		{"max_interval: 30m", "max_interval: 1s", "max_interval must be at least"},
		{"multiplier: 3", "multiplier: 0.5", "multiplier must be finite"},
		{"jitter: 0", "jitter: 1.5", "jitter must be between"},
		{"jitter: 0", "jitter: .nan", "jitter must be between"},
		{"chain:", "webhook_configs: [{url: 'http://localhost:8080'}]\n    chain:", "cannot combine chain"},
		{"pushover_configs: [{user_key: alice, token: private-app}]", "", "exactly one integration"},
		{"pushover_configs:", "webhook_configs: [{url: 'http://localhost:8080'}]\n    pushover_configs:", "exactly one integration"},
		{"timeout: 8s", "timeout_typo: 1s", "timeout_typo"},
		{"steps:\n        - receiver: app\n        - receiver: mail\n          timeout: 8s", "steps: []", "at least one step"},
	} {
		t.Run(tc.replacement, func(t *testing.T) {
			_, err := Load(strings.Replace(chainYAML, tc.old, tc.replacement, 1))
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestDeliveryQuotaAndCredentialRotation(t *testing.T) {
	t.Parallel()
	tokenFile := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("private-app\n"), 0o600))
	c, err := Load(strings.Replace(chainYAML, "token: private-app", "token_file: "+tokenFile, 1))
	require.NoError(t, err)
	leaf := c.Receivers[1]
	inline, err := Load(chainYAML)
	require.NoError(t, err)
	key := leaf.PushoverQuotaKey(0)
	revision := c.DeliveryRevision(leaf)
	require.Equal(t, inline.Receivers[1].PushoverQuotaKey(0), key)
	require.NotContains(t, key, "private-app")
	require.NoError(t, os.WriteFile(tokenFile, []byte("new-private-app"), 0o600))
	require.NotEqual(t, key, leaf.PushoverQuotaKey(0))
	require.NotEqual(t, revision, c.DeliveryRevision(leaf))
}
