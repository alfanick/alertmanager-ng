// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package email

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	commoncfg "github.com/prometheus/common/config"
	"github.com/prometheus/common/promslog"
	"github.com/stretchr/testify/require"

	amcommoncfg "github.com/prometheus/alertmanager/config/common"
	"github.com/prometheus/alertmanager/notify"
	"github.com/prometheus/alertmanager/notify/test"
)

func stalledSMTP(t *testing.T, implicit bool) (*Email, net.Listener) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	host, port, err := net.SplitHostPort(listener.Addr().String())
	require.NoError(t, err)
	cfg := &EmailConfig{
		Headers:          map[string]string{},
		Smarthost:        amcommoncfg.HostPort{Host: host, Port: port},
		ForceImplicitTLS: &implicit, TLSConfig: &commoncfg.TLSConfig{},
	}
	return New(cfg, test.CreateTmpl(t), promslog.NewNopLogger()), listener
}

func TestManagedSMTPDeadline(t *testing.T) {
	t.Parallel()
	for _, implicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("implicitTLS=%t", implicit), func(t *testing.T) {
			e, listener := stalledSMTP(t, implicit)
			ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
			defer cancel()
			done := make(chan notify.NotifyVerdict, 1)
			go func() { done <- e.Notify(notify.WithDelivery(ctx, &notify.Delivery{})) }()
			require.NoError(t, listener.(*net.TCPListener).SetDeadline(time.Now().Add(2*time.Second)))
			conn, err := listener.Accept()
			require.NoError(t, err)
			defer conn.Close()
			select {
			case result := <-done:
				require.Error(t, result.Err())
				require.True(t, result.ShouldRetry())
			case <-time.After(2 * time.Second):
				t.Fatal("SMTP greeting/handshake ignored attempt deadline")
			}
		})
	}
}

func TestManagedSMTPCancelDuringGreeting(t *testing.T) {
	t.Parallel()
	e, listener := stalledSMTP(t, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan notify.NotifyVerdict, 1)
	go func() { done <- e.Notify(notify.WithDelivery(ctx, &notify.Delivery{})) }()
	require.NoError(t, listener.(*net.TCPListener).SetDeadline(time.Now().Add(2*time.Second)))
	conn, err := listener.Accept()
	require.NoError(t, err)
	defer conn.Close()
	cancel()
	select {
	case result := <-done:
		require.Error(t, result.Err())
	case <-time.After(2 * time.Second):
		t.Fatal("SMTP greeting ignored cancellation")
	}
}
