// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package pushover

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	commoncfg "github.com/prometheus/common/config"
	"github.com/prometheus/common/model"
	"github.com/prometheus/common/promslog"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
	"github.com/prometheus/alertmanager/notify"
	"github.com/prometheus/alertmanager/notify/test"
)

func managedPushover(t *testing.T, handler http.HandlerFunc) *Notifier {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	cfg := DefaultPushoverConfig
	cfg.TokenFile = filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(cfg.TokenFile, []byte("token-secret\n"), 0o600))
	cfg.UserKey = "private-user"
	cfg.HTTPConfig = &commoncfg.HTTPClientConfig{}
	cfg.Priority = "2"
	n, err := New(&cfg, test.CreateTmpl(t), promslog.NewNopLogger())
	require.NoError(t, err)
	n.apiURL = server.URL + "/1/messages.json"
	return n
}

func sendManaged(t *testing.T, n *Notifier, d *notify.Delivery) notify.NotifyVerdict {
	t.Helper()
	ctx := notify.WithDelivery(notify.WithGroupKey(t.Context(), "g"), d)
	i := notify.NewIntegration(n, n.conf, "pushover", 0, "primary")
	return i.Notify(ctx, alert.New(model.Alert{}, time.Time{}, false))
}

func TestManagedPushoverReceipts(t *testing.T) {
	t.Parallel()
	n := managedPushover(t, func(w http.ResponseWriter, r *http.Request) {
		if r.FormValue("token") != "token-secret" || (r.Method == http.MethodPost && r.URL.RawQuery != "") {
			http.Error(w, "invalid token transport", http.StatusBadRequest)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /1/messages.json":
			if r.PostFormValue("user") != "private-user" || r.PostFormValue("priority") != "2" {
				http.Error(w, "invalid form", http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, `{"status":1,"receipt":"provider-ID_123"}`)
		case "GET /1/receipts/provider-ID_123.json":
			fmt.Fprint(w, `{"status":1,"acknowledged":1,"expired":0}`)
		case "GET /1/receipts/expired.json":
			fmt.Fprint(w, `{"status":1,"acknowledged":0,"expired":1}`)
		case "POST /1/receipts/provider-ID_123/cancel.json":
			fmt.Fprint(w, `{"status":1}`)
		default:
			http.Error(w, "token-secret", http.StatusBadRequest)
		}
	})
	d := &notify.Delivery{}
	require.NoError(t, sendManaged(t, n, d).Err())
	require.Equal(t, "provider-ID_123", d.Receipt)
	require.WithinDuration(t, time.Now().Add(time.Hour), d.ReceiptExpiresAt, 3*time.Second)
	ack, expired, err := n.Receipt(t.Context(), d.Receipt, false)
	require.NoError(t, err)
	require.True(t, ack)
	require.False(t, expired)
	ack, expired, err = n.Receipt(t.Context(), "expired", false)
	require.NoError(t, err)
	require.False(t, ack)
	require.True(t, expired)
	_, expired, err = n.Receipt(t.Context(), d.Receipt, true)
	require.NoError(t, err)
	require.True(t, expired)
	for _, id := range []string{"../invalid", "private-receipt"} {
		_, _, err = n.Receipt(t.Context(), id, false)
		require.Error(t, err)
		require.NotContains(t, err.Error(), "token-secret")
		require.NotContains(t, err.Error(), id)
	}
}

func TestManagedPushoverResponses(t *testing.T) {
	t.Parallel()
	reset := time.Now().Truncate(time.Second).Add(24 * time.Hour)
	for _, tc := range []struct {
		name                      string
		status                    int
		body                      string
		exhausted, success, retry bool
		reason                    notify.Reason
	}{
		{"monthly quota", 429, `{"status":0}`, true, false, true, notify.RateLimitedReason},
		{"generic rate limit", 429, "", false, false, true, notify.RateLimitedReason},
		{"last accepted", 200, `{"status":1}`, true, true, false, notify.DefaultReason},
		{"transient", 503, "token-secret", false, false, true, notify.ServerErrorReason},
		{"auth", 401, `{"status":0,"errors":["token-secret"]}`, false, false, false, notify.AuthErrorReason},
		{"bad parameters", 400, `{"status":0}`, false, false, false, notify.ConfigErrorReason},
		{"application rejection", 200, `{"status":0}`, false, false, false, notify.ConfigErrorReason},
		{"malformed", 200, "token-secret", false, false, true, notify.RequestErrorReason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := managedPushover(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("X-Limit-App-Reset", strconv.FormatInt(reset.Unix(), 10))
				if tc.exhausted {
					w.Header().Set("X-Limit-App-Remaining", "0")
				}
				if tc.status == 429 {
					w.Header().Set("Retry-After", "60")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			d := &notify.Delivery{}
			v := sendManaged(t, n, d)
			if tc.success {
				require.NoError(t, v.Err())
			} else {
				require.Error(t, v.Err())
				require.NotContains(t, v.Err().Error(), "token-secret")
			}
			require.Equal(t, tc.retry, v.ShouldRetry())
			require.Equal(t, tc.reason, v.Reason())
			require.Equal(t, tc.exhausted, d.Quota)
			if tc.exhausted {
				require.Equal(t, reset.Unix(), d.RetryAt.Unix())
			} else if tc.status == 429 {
				require.WithinDuration(t, time.Now().Add(time.Minute), d.RetryAt, time.Second)
			}
		})
	}
}

func TestManagedPushoverCalendarReset(t *testing.T) {
	t.Parallel()
	// At midnight UTC the date in Chicago is still the previous month.
	for _, month := range []time.Month{time.January, time.July} {
		now := time.Date(2027, month, 1, 0, 3, 0, 0, time.UTC)
		hour := 6
		if month == time.July {
			hour = 5
		}
		reset := quotaReset(nil, []string{"monthly message limit exceeded"}, now)
		require.Equal(t, time.Date(2027, month, 1, hour, 0, 0, 0, time.UTC), reset.UTC())
	}
}
