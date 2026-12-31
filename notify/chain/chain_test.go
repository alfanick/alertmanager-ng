// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package chain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
	"github.com/prometheus/alertmanager/notify"
)

type sender func(ctx context.Context, alerts ...*alert.Alert) notify.NotifyVerdict

func (f sender) Notify(ctx context.Context, alerts ...*alert.Alert) notify.NotifyVerdict {
	return f(ctx, alerts...)
}
func (sender) SendResolved() bool { return true }

func leaf(name string, f sender) Step {
	return Step{Name: name, Integration: notify.NewIntegration(f, f, name, 0, name), Timeout: time.Second, Backoff: Backoff{InitialInterval: 30 * time.Second, MaxInterval: time.Hour, Multiplier: 2, RespectRetryAfter: true}}
}

type fixture struct {
	now  time.Time
	path string
	s    *Store
	reg  *prometheus.Registry
}

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{now: time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC), path: filepath.Join(t.TempDir(), "private", "delivery?.db"), reg: prometheus.NewRegistry()}
	f.restart(t)
	t.Cleanup(func() { require.NoError(t, f.s.Close()) })
	return f
}

func (f *fixture) restart(t *testing.T) {
	t.Helper()
	if f.s != nil {
		require.NoError(t, f.s.Close())
	}
	s, err := Open(f.path, f.reg)
	require.NoError(t, err)
	s.now = func() time.Time { return f.now }
	f.s = s
}

func (f *fixture) status(t *testing.T) Status {
	t.Helper()
	st, err := f.s.Snapshot(t.Context())
	require.NoError(t, err)
	return st
}

func (f *fixture) alarm(name string) *alert.Alert {
	return alert.New(model.Alert{Labels: model.LabelSet{"alertname": model.LabelValue(name)}, StartsAt: f.now.Add(-time.Hour)}, f.now, false)
}

func (f *fixture) exec(t *testing.T, p Policy, alerts ...*alert.Alert) (time.Time, error) {
	t.Helper()
	var next time.Time
	ctx := notify.WithReceiverName(t.Context(), p.Name)
	ctx = notify.WithGroupKey(ctx, "fleet")
	ctx = notify.WithRepeatInterval(ctx, 24*time.Hour)
	ctx = WithWakeup(ctx, func(when time.Time) { next = when })
	_, _, err := f.s.NewStage(p).Exec(ctx, slog.Default(), alerts...)
	return next, err
}

func TestQuotaFallbackRestartAndResolution(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var pushes int
	var messages []string
	errSecret := errors.New("must-not-leak")
	reset := f.now.Add(48 * time.Hour)
	primary := leaf("pushover", func(ctx context.Context, as ...*alert.Alert) notify.NotifyVerdict {
		pushes++
		if pushes == 1 {
			d := notify.DeliveryFromContext(ctx)
			d.Quota, d.RetryAt = true, reset
			return notify.Unrecoverable(errSecret, notify.RateLimitedReason)
		}
		return notify.Success()
	})
	primary.Backoff.RespectRetryAfter = false
	email := leaf("email", func(ctx context.Context, as ...*alert.Alert) notify.NotifyVerdict {
		messages = append(messages, notify.DeliveryFromContext(ctx).AckURL)
		return notify.Success()
	})
	p := Policy{Name: "urgent", Steps: []Step{primary, email}, AckURL: "https://tail.example/ng/ack", RepeatInterval: time.Hour}
	a, b := f.alarm("nas"), f.alarm("cpu")
	next, err := f.exec(t, p, a, b)
	require.NoError(t, err)
	require.Equal(t, f.now.Add(time.Hour), next)
	require.Equal(t, 1, pushes)
	require.Len(t, messages, 1)
	require.True(t, strings.HasPrefix(messages[0], p.AckURL+"#"))
	token := strings.TrimPrefix(messages[0], p.AckURL+"#")
	st := f.status(t)
	require.Equal(t, 2, st.PendingAcknowledgements)
	require.Zero(t, st.PendingNotifications)
	require.Len(t, st.Receivers, 2)
	require.Equal(t, "quota", st.Receivers[1].Reason)
	require.Equal(t, reset, *st.Receivers[1].NextRetry)
	redacted, err := json.Marshal(st)
	require.NoError(t, err)
	require.NotContains(t, string(redacted), errSecret.Error())
	require.NotContains(t, string(redacted), token)
	f.restart(t)
	n, err := f.s.Preview(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	n, err = f.s.Preview(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	f.now = f.now.Add(time.Hour)
	_, err = f.exec(t, p, a, b)
	require.NoError(t, err)
	require.Equal(t, 1, pushes)
	require.Len(t, messages, 2)
	c := f.alarm("new")
	_, err = f.exec(t, p, a, b, c)
	require.NoError(t, err)
	require.Len(t, messages, 3)
	ok, err := f.s.Acknowledge(t.Context(), token)
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = f.s.Acknowledge(t.Context(), token)
	require.NoError(t, err)
	require.False(t, ok)
	require.Equal(t, 1, f.status(t).PendingAcknowledgements)
	f.now = f.now.Add(time.Hour)
	_, err = f.exec(t, p, a, b, c)
	require.NoError(t, err)
	require.Len(t, messages, 4)
	a.EndsAt = f.now
	_, err = f.exec(t, p, a, b, c)
	require.NoError(t, err)
	require.Len(t, messages, 5)
	require.Empty(t, messages[4])
	require.Equal(t, 1, pushes)
	_, err = f.exec(t, p, a, b, c)
	require.NoError(t, err)
	require.Len(t, messages, 5)
	// Another logical chain shares the protected destination during cooldown.
	ordinary := Policy{Name: "ordinary", Steps: []Step{primary, email}}
	_, err = f.exec(t, ordinary, f.alarm("quiet"))
	require.NoError(t, err)
	require.Len(t, messages, 6)
	require.Equal(t, 1, pushes)
	f.now = reset
	_, err = f.exec(t, ordinary, f.alarm("fresh"))
	require.NoError(t, err)
	require.Equal(t, 2, pushes)
	require.Len(t, messages, 6)
	require.Empty(t, f.status(t).Receivers[1].Reason)
	require.Nil(t, f.status(t).Receivers[1].NextRetry)
	// A refire is a new occurrence even if the label fingerprint is unchanged.
	_, err = f.exec(t, p, f.alarm("nas"))
	require.NoError(t, err)
	require.Equal(t, 3, pushes)
	n, err = f.s.Preview(t.Context(), token)
	require.NoError(t, err)
	require.Zero(t, n)
	metrics, err := f.reg.Gather()
	require.NoError(t, err)
	var names []string
	for _, metric := range metrics {
		names = append(names, metric.GetName())
	}
	require.Contains(t, names, "alertmanager_ng_delivery_fallbacks_total")
	require.Contains(t, names, "alertmanager_ng_receiver_backoff_seconds")
	require.Contains(t, names, "alertmanager_ng_pending_notifications")
}

func TestBackoffAcrossDispatchRestartAndRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var calls int
	fail := true
	primary := leaf("webhook", func(_ context.Context, as ...*alert.Alert) notify.NotifyVerdict {
		calls++
		if fail {
			return notify.Retry(0, errors.New("failure"), notify.ServerErrorReason)
		}
		return notify.Success()
	})
	p := Policy{Name: "single", Steps: []Step{primary}, RepeatOrdinary: true}
	a := f.alarm("disk")
	for i, seconds := range []int{30, 60, 120, 240, 480, 960, 1920, 3600, 3600} {
		next, err := f.exec(t, p, a)
		var due pendingError
		require.ErrorAs(t, err, &due)
		require.Equal(t, i+1, calls)
		require.True(t, next.Equal(f.now.Add(time.Duration(seconds)*time.Second)))
		require.True(t, due.RetryAt().Equal(next))
		if i == 2 {
			f.restart(t)
		}
		f.now = next.Add(-time.Nanosecond)
		again, err := f.exec(t, p, a)
		require.Error(t, err)
		require.True(t, next.Equal(again))
		require.Equal(t, i+1, calls)
		st := f.status(t)
		require.Equal(t, 1, st.PendingNotifications)
		require.Equal(t, i+1, st.Receivers[0].ConsecutiveFailures)
		f.now = next
	}
	fail = false
	_, err := f.exec(t, p, a)
	require.NoError(t, err)
	require.Equal(t, 10, calls)
	st := f.status(t)
	require.Zero(t, st.PendingNotifications)
	require.Zero(t, st.Receivers[0].ConsecutiveFailures)
	_, err = f.exec(t, p, a)
	require.NoError(t, err)
	require.Equal(t, 10, calls)
	f.now = f.now.Add(24 * time.Hour)
	_, err = f.exec(t, p, a)
	require.NoError(t, err)
	require.Equal(t, 11, calls)
	// The dispatcher must retain a resolution until its owner accepts it.
	fail = true
	a.EndsAt = f.now
	next, err := f.exec(t, p, a)
	require.Error(t, err)
	require.Equal(t, 12, calls)
	_, err = f.exec(t, p, a)
	require.Error(t, err)
	require.Equal(t, 12, calls)
	fail = false
	f.now = next
	_, err = f.exec(t, p, a)
	require.NoError(t, err)
	require.Equal(t, 13, calls)
	require.Zero(t, f.status(t).PendingNotifications)
}

func TestBackoffBounds(t *testing.T) {
	t.Parallel()
	b := Backoff{Multiplier: 2, Jitter: .1, InitialInterval: 30 * time.Second, MaxInterval: time.Hour}
	for range 100 {
		require.GreaterOrEqual(t, b.delay(1), 27*time.Second)
		require.LessOrEqual(t, b.delay(1), 33*time.Second)
		require.Equal(t, time.Hour, b.delay(1026))
	}
	b.Disabled = true
	require.Zero(t, b.delay(2))
}

func TestRetryAfterAndPermanentRecovery(t *testing.T) {
	t.Parallel()
	f := setup(t)
	calls := 0
	code := notify.RateLimitedReason
	p := Policy{Name: "single", Steps: []Step{leaf("webhook", func(ctx context.Context, as ...*alert.Alert) notify.NotifyVerdict {
		calls++
		if code == notify.RateLimitedReason {
			return notify.Retry(3*time.Hour, errors.New("slow down"), code)
		}
		return notify.Unrecoverable(errors.New("bad config"), code)
	})}}
	a := f.alarm("storage")
	next, err := f.exec(t, p, a)
	require.Error(t, err)
	require.True(t, next.Equal(f.now.Add(3*time.Hour)))
	p.Steps[0].Revision = "new"
	_, err = f.exec(t, p, a)
	require.Error(t, err)
	require.Equal(t, 1, calls)
	code = notify.AuthErrorReason
	f.now = next
	_, err = f.exec(t, p, a)
	require.Error(t, err)
	require.True(t, f.status(t).Receivers[0].Blocked)
	f.now = f.now.Add(time.Hour)
	_, err = f.exec(t, p, a)
	require.Error(t, err)
	require.Equal(t, 2, calls)
	require.NoError(t, f.s.Recover(t.Context(), "webhook"))
	_, err = f.exec(t, p, a)
	require.Error(t, err)
	require.Equal(t, 3, calls)
	p.Steps[0].Revision = "rotated"
	_, err = f.exec(t, p, a)
	require.Error(t, err)
	require.Equal(t, 4, calls)
}

func TestSingleRecoveryProbeAcrossGroups(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var calls atomic.Int32
	p := Policy{Name: "common", Steps: []Step{leaf("shared", func(ctx context.Context, as ...*alert.Alert) notify.NotifyVerdict {
		calls.Add(1)
		return notify.Retry(0, errors.New("busy"), notify.ServerErrorReason)
	})}}
	a := f.alarm("test")
	for i := 1; i <= 2; i++ {
		var wg sync.WaitGroup
		for j := range 24 {
			wg.Go(func() {
				ctx := notify.WithGroupKey(t.Context(), fmt.Sprint(j))
				_, _, err := f.s.NewStage(p).Exec(ctx, slog.Default(), a)
				if err == nil {
					t.Error("unexpected successful delivery")
				}
			})
		}
		wg.Wait()
		require.Equal(t, int32(i), calls.Load())
		f.now = f.now.Add(30 * time.Second)
	}
	require.Equal(t, 24, f.status(t).PendingNotifications)
}

func TestSharedQuotaSurvivesLastSuccessfulSubmission(t *testing.T) {
	t.Parallel()
	f := setup(t)
	reset := f.now.Add(48 * time.Hour)
	var pushes, backups int
	send := func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		pushes++
		d := notify.DeliveryFromContext(ctx)
		d.Quota, d.RetryAt = true, reset
		return notify.Success()
	}
	warning := leaf("push-warning", send)
	emergency := leaf("push-critical", send)
	warning.QuotaKey = "opaque-account-id"
	emergency.QuotaKey = warning.QuotaKey
	email := leaf("email", func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		backups++
		return notify.Success()
	})
	w := Policy{Name: "warning", Steps: []Step{warning, email}}
	c := Policy{Name: "emergency", Steps: []Step{emergency, email}}
	_, err := f.exec(t, w, f.alarm("slow"))
	require.NoError(t, err)
	f.restart(t)
	a := f.alarm("down")
	_, err = f.exec(t, c, a)
	require.NoError(t, err)
	require.Equal(t, 1, pushes)
	require.Equal(t, 1, backups)
	st, err := json.Marshal(f.status(t))
	require.NoError(t, err)
	require.NotContains(t, string(st), warning.QuotaKey)
	f.now = reset
	_, err = f.exec(t, c, a, f.alarm("another"))
	require.NoError(t, err)
	require.Equal(t, 2, pushes)
	require.Equal(t, 1, backups)
}

func TestReceiptAckExpiryAndCancellation(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var submissions, resolutions, polls, cancellations, backups int
	var ack, expired, fail bool
	primary := leaf("pushover", func(ctx context.Context, as ...*alert.Alert) notify.NotifyVerdict {
		if as[0].ResolvedAt(f.now) {
			resolutions++
			return notify.Success()
		}
		submissions++
		d := notify.DeliveryFromContext(ctx)
		d.Receipt = fmt.Sprintf("receipt-%d", submissions)
		d.ReceiptExpiresAt = f.now.Add(2 * time.Hour)
		return notify.Success()
	})
	primary.Receipt = func(ctx context.Context, id string, cancel bool) (bool, bool, error) {
		require.Equal(t, fmt.Sprintf("receipt-%d", submissions), id)
		if cancel {
			cancellations++
		} else {
			polls++
		}
		if fail {
			return false, false, errors.New("provider unavailable")
		}
		return ack, expired, nil
	}
	email := leaf("email", func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		backups++
		return notify.Success()
	})
	p := Policy{Name: "emergency", Steps: []Step{primary, email}, RepeatInterval: time.Hour, AckURL: "https://alerts.example/ng/ack"}
	a, b := f.alarm("a"), f.alarm("b")
	next, err := f.exec(t, p, a, b)
	require.NoError(t, err)
	require.True(t, next.Equal(f.now.Add(time.Minute)))
	f.restart(t)
	_, err = f.exec(t, p, a, b)
	require.NoError(t, err)
	require.Zero(t, polls)
	f.now = f.now.Add(time.Hour)
	fail = true
	_, err = f.exec(t, p, a, b)
	require.NoError(t, err)
	require.Equal(t, 1, polls)
	require.Equal(t, 1, submissions)
	require.Zero(t, backups)
	fail = false
	// A shared provider receipt remains active until every member resolves.
	a.EndsAt = f.now
	_, err = f.exec(t, p, a, b)
	require.NoError(t, err)
	require.Equal(t, 1, resolutions)
	require.Zero(t, cancellations)
	ack = true
	f.now = f.now.Add(time.Minute)
	_, err = f.exec(t, p, b)
	require.NoError(t, err)
	require.Equal(t, 2, polls)
	require.Zero(t, f.status(t).PendingAcknowledgements)
	f.now = f.now.Add(2 * time.Hour)
	_, err = f.exec(t, p, b)
	require.NoError(t, err)
	require.Equal(t, 1, submissions)
	require.Equal(t, 2, polls)
	ack = false
	c := f.alarm("c")
	_, err = f.exec(t, p, b, c)
	require.NoError(t, err)
	require.Equal(t, 2, submissions)
	f.now = f.now.Add(2 * time.Hour)
	expired = true
	_, err = f.exec(t, p, b, c)
	require.NoError(t, err)
	require.Equal(t, 3, submissions)
	require.Zero(t, backups)
	expired = false
	c.EndsAt = f.now
	fail = true
	next, err = f.exec(t, p, b, c)
	require.Error(t, err)
	require.Equal(t, 1, cancellations)
	require.Equal(t, 2, resolutions)
	require.True(t, next.Equal(f.now.Add(time.Minute)))
	f.restart(t)
	_, err = f.exec(t, p, b, c)
	require.Error(t, err)
	require.Equal(t, 1, cancellations)
	fail = false
	f.now = next
	_, err = f.exec(t, p, b, c)
	require.NoError(t, err)
	require.Equal(t, 2, cancellations)
	require.Equal(t, 2, resolutions)
	require.Zero(t, backups)
	require.Zero(t, f.status(t).PendingAcknowledgements)
}

func TestTimeoutAndFailedBackup(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var first, second int
	push := leaf("pushover", func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		first++
		<-ctx.Done()
		return notify.Retry(0, ctx.Err(), notify.ServerErrorReason)
	})
	push.Timeout = time.Millisecond
	backup := leaf("email", func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		second++
		if second == 1 {
			return notify.Retry(0, errors.New("busy"), notify.ServerErrorReason)
		}
		return notify.Success()
	})
	backup.Backoff.InitialInterval = 15 * time.Second
	p := Policy{Name: "normal", Steps: []Step{push, backup}}
	a := f.alarm("service")
	next, err := f.exec(t, p, a)
	require.Error(t, err)
	require.True(t, next.Equal(f.now.Add(15*time.Second)))
	require.Equal(t, 1, first)
	require.Equal(t, 1, second)
	f.now = next
	next, err = f.exec(t, p, a)
	require.NoError(t, err)
	require.True(t, next.IsZero())
	require.Equal(t, 1, first)
	require.Equal(t, 2, second)
	require.Zero(t, f.status(t).PendingNotifications)
	// The primary's cooldown ending does not page again after a backup accepted.
	f.now = f.now.Add(24 * time.Hour)
	_, err = f.exec(t, p, a)
	require.NoError(t, err)
	require.Equal(t, 1, first)
	require.Equal(t, 2, second)
}

func TestRapidRefireSupersedesReceiptAndToken(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var calls, tokens []string
	primary := leaf("pushover", func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		d := notify.DeliveryFromContext(ctx)
		tokens = append(tokens, strings.Split(d.AckURL, "#")[1])
		d.Receipt = fmt.Sprintf("push-%d", len(tokens))
		d.ReceiptExpiresAt = f.now.Add(2 * time.Hour)
		calls = append(calls, d.Receipt)
		return notify.Success()
	})
	primary.Receipt = func(_ context.Context, id string, cancel bool) (bool, bool, error) {
		calls = append(calls, fmt.Sprintf("cancel-%s-%t", id, cancel))
		return false, true, nil
	}
	p := Policy{Name: "emergency", Steps: []Step{primary}, RepeatInterval: time.Hour, AckURL: "https://alerts.example/ng/ack"}
	_, err := f.exec(t, p, f.alarm("disk"))
	require.NoError(t, err)
	f.restart(t)
	f.now = f.now.Add(time.Minute)
	// A different start time replaces the old alert before its resolution
	// is replayed. Submit the new alarm before contacting the receipt API.
	_, err = f.exec(t, p, f.alarm("disk"))
	require.NoError(t, err)
	require.Equal(t, []string{"push-1", "push-2", "cancel-push-1-true"}, calls)
	n, err := f.s.Preview(t.Context(), tokens[0])
	require.NoError(t, err)
	require.Zero(t, n)
	ok, err := f.s.Acknowledge(t.Context(), tokens[0])
	require.NoError(t, err)
	require.False(t, ok)
	n, err = f.s.Preview(t.Context(), tokens[1])
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 1, f.status(t).PendingAcknowledgements)
}

func TestPendingReminderClearsOnAcknowledgement(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var calls int
	var token string
	email := leaf("email", func(ctx context.Context, _ ...*alert.Alert) notify.NotifyVerdict {
		calls++
		if calls > 1 {
			return notify.Retry(0, errors.New("offline"), notify.ServerErrorReason)
		}
		token = strings.Split(notify.DeliveryFromContext(ctx).AckURL, "#")[1]
		return notify.Success()
	})
	p := Policy{Name: "critical", Steps: []Step{email}, RepeatInterval: time.Hour, AckURL: "https://alerts.example/ng/ack"}
	a := f.alarm("service")
	_, err := f.exec(t, p, a)
	require.NoError(t, err)
	f.now = f.now.Add(time.Hour)
	next, err := f.exec(t, p, a)
	require.Error(t, err)
	f.restart(t)
	st := f.status(t)
	require.Equal(t, 1, st.PendingNotifications)
	require.Equal(t, 1, st.PendingAcknowledgements)
	ok, err := f.s.Acknowledge(t.Context(), token)
	require.NoError(t, err)
	require.True(t, ok)
	f.now = next
	_, err = f.exec(t, p, a)
	require.NoError(t, err)
	require.Equal(t, 2, calls)
	st = f.status(t)
	require.Zero(t, st.PendingAcknowledgements)
	require.Zero(t, st.PendingNotifications)
}

func TestAcknowledgeAlertConfirmsOnlyThatAlert(t *testing.T) {
	t.Parallel()
	f := setup(t)
	var calls int
	push := leaf("push", func(context.Context, ...*alert.Alert) notify.NotifyVerdict {
		calls++
		return notify.Success()
	})
	p := Policy{Name: "critical", Steps: []Step{push}, RepeatInterval: time.Hour, AckURL: "https://alerts.example/ng/ack"}
	disk, web := f.alarm("disk"), f.alarm("web")
	n, err := f.s.AcknowledgeAlert(t.Context(), uint64(disk.Fingerprint()))
	require.NoError(t, err)
	require.Zero(t, n)
	_, err = f.exec(t, p, disk, web)
	require.NoError(t, err)
	require.Equal(t, 2, f.status(t).PendingAcknowledgements)

	n, err = f.s.AcknowledgeAlert(t.Context(), uint64(disk.Fingerprint()))
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, 1, f.status(t).PendingAcknowledgements)
	require.Equal(t, "acknowledged", f.status(t).History[0].Action)
	n, err = f.s.AcknowledgeAlert(t.Context(), uint64(disk.Fingerprint()))
	require.NoError(t, err)
	require.Zero(t, n)

	// The other alert is still repeated.
	sent := calls
	f.now = f.now.Add(2 * time.Hour)
	_, err = f.exec(t, p, disk, web)
	require.NoError(t, err)
	require.Equal(t, sent+1, calls)

	// The same alert starting again needs a new acknowledgement.
	again := f.alarm("disk")
	_, err = f.exec(t, p, again, web)
	require.NoError(t, err)
	require.Equal(t, 2, f.status(t).PendingAcknowledgements)
}
