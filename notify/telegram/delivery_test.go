// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package telegram

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	commoncfg "github.com/prometheus/common/config"
	"github.com/prometheus/common/model"
	"github.com/prometheus/common/promslog"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
	amcommoncfg "github.com/prometheus/alertmanager/config/common"
	"github.com/prometheus/alertmanager/notify"
	"github.com/prometheus/alertmanager/notify/test"
)

func TestManagedTelegram(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"timeout", "flood"} {
		t.Run(mode, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				if mode == "timeout" {
					select {
					case <-r.Context().Done():
					case <-time.After(3 * time.Second):
						t.Error("Telegram request ignored the step deadline")
					}
					return
				}
				w.Header().Set("Retry-After", "90")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"ok":false,"error_code":429,"description":"Too Many Requests: retry after 90","parameters":{"retry_after":90}}`)
			}))
			defer srv.Close()
			u, err := url.Parse(srv.URL)
			require.NoError(t, err)
			cfg := &TelegramConfig{
				Message: "test", BotToken: "private-token", HTTPConfig: &commoncfg.HTTPClientConfig{},
				APIUrl: &amcommoncfg.URL{URL: u},
			}
			n, err := New(cfg, test.CreateTmpl(t), promslog.NewNopLogger())
			require.NoError(t, err)
			i := notify.NewIntegration(n, cfg, "telegram", 0, "private")
			d := &notify.Delivery{}
			ctx, cancel := context.WithTimeout(notify.WithGroupKey(notify.WithDelivery(t.Context(), d), "g"), 300*time.Millisecond)
			defer cancel()
			result := i.Notify(ctx, alert.New(model.Alert{}, time.Time{}, false))
			require.Error(t, result.Err())
			require.NotContains(t, result.Err().Error(), "private-token")
			if mode == "flood" {
				require.Equal(t, notify.RateLimitedReason, result.Reason())
				require.Equal(t, 90*time.Second, result.Delay())
				require.WithinDuration(t, time.Now().Add(90*time.Second), d.RetryAt, 2*time.Second)
			}
		})
	}
}
