// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/prometheus/common/promslog"
	"github.com/stretchr/testify/require"

	"github.com/prometheus/alertmanager/alert"
	"github.com/prometheus/alertmanager/eventrecorder"
	"github.com/prometheus/alertmanager/template"
)

func TestDeliveryAckTemplate(t *testing.T) {
	t.Parallel()
	tmpl, err := template.FromGlobs(nil)
	require.NoError(t, err)
	tmpl.ExternalURL = &url.URL{Scheme: "https", Host: "am.example.org"}
	const link = "https://private.example.org/ng/ack#token"
	const html = `{{ template "email.default.html" . }}`
	logger := promslog.NewNopLogger()
	data := GetTemplateData(t.Context(), tmpl, nil, logger)
	body, err := tmpl.ExecuteHTMLString(html, data)
	require.NoError(t, err)
	require.NotContains(t, body, "Acknowledge")
	ctx := WithDelivery(t.Context(), &Delivery{AckURL: link})
	data = GetTemplateData(ctx, tmpl, nil, logger)
	body, err = tmpl.ExecuteHTMLString(html, data)
	require.NoError(t, err)
	require.Contains(t, body, `href="`+link+`"`)
	require.Contains(t, body, "Acknowledge")
	text, err := tmpl.ExecuteTextString("{{ .AckURL }}", data)
	require.NoError(t, err)
	require.Equal(t, link, text)
	payload, err := json.Marshal(data)
	require.NoError(t, err)
	require.NotContains(t, string(payload), link)
	require.NotContains(t, string(payload), "AckURL")
}

func TestDeliverySMTPClassification(t *testing.T) {
	t.Parallel()
	d := Delivery{}
	for _, tc := range []struct {
		code   int
		reason Reason
		retry  bool
	}{
		{421, ServerErrorReason, true},
		{451, ServerErrorReason, true},
		{535, AuthErrorReason, false},
		{550, ConfigErrorReason, false},
	} {
		smtpErr := &textproto.Error{Code: tc.code, Msg: "secret response detail"}
		verdict := d.classify(Retry(0, fmt.Errorf("SMTP failed: %w", smtpErr), DefaultReason))
		require.Error(t, verdict.Err())
		require.NotContains(t, verdict.Err().Error(), "secret")
		require.Equal(t, tc.reason, verdict.Reason())
		require.Equal(t, tc.retry, verdict.ShouldRetry())
	}
}

func TestDeliveryEventRecorder(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	recorder := eventrecorder.NewRecorderFromConfig(eventrecorder.Config{
		FileOutputs: []eventrecorder.FileOutputConfig{{Name: "local", Path: path}},
	}, "local", promslog.NewNopLogger(), nil)
	integration := NewIntegration(notifierFunc(func(context.Context, ...*alert.Alert) NotifyVerdict {
		return Success()
	}), sendResolved(false), "webhook", 0, "primary").WithDeliveryRecorder(recorder)
	ctx := WithGroupKey(eventrecorder.WithEventRecording(t.Context()), "group")
	ctx = WithNotificationReason(ctx, ReasonFirstNotification)
	ctx = WithDelivery(ctx, &Delivery{AckURL: "https://private.example.org/ng/ack#secret"})
	a := alert.New(model.Alert{
		Labels:   model.LabelSet{"alertname": "Example"},
		StartsAt: time.Now(), EndsAt: time.Now().Add(time.Hour),
	}, time.Time{}, false)
	require.NoError(t, integration.Notify(ctx, a).Err())
	require.NoError(t, recorder.Close())
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(raw), "Example")
	require.Contains(t, string(raw), "webhook")
	require.NotContains(t, string(raw), "secret")
}
