// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package notify

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/textproto"
	"time"

	"github.com/prometheus/alertmanager/eventrecorder"
)

// Delivery carries a single chain step's template input and response metadata.
// It is scoped to one synchronous call to Integration.Notify.
type Delivery struct {
	AckURL           string
	Receipt          string
	ReceiptExpiresAt time.Time
	RetryAt          time.Time
	Quota            bool
	status           int
}

type deliveryKey struct{}

// WithDelivery enables NG delivery metadata for one attempt.
func WithDelivery(ctx context.Context, d *Delivery) context.Context {
	return context.WithValue(ctx, deliveryKey{}, d)
}

// DeliveryFromContext returns nil for unmodified upstream pipelines.
func DeliveryFromContext(ctx context.Context) *Delivery {
	d, _ := ctx.Value(deliveryKey{}).(*Delivery)
	return d
}

// Record provider feedback at the transport boundary. Several integrations do
// their own HTTP status classification and do not inspect Retry-After.
type deliveryTransport struct {
	http.RoundTripper
	managed http.RoundTripper
}

func (t deliveryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	d := DeliveryFromContext(req.Context())
	if d == nil {
		return t.RoundTripper.RoundTrip(req)
	}
	// Keep managed notification URLs (which may contain bot credentials)
	// out of HTTP traces. The integration span still reports the result.
	resp, err := t.managed.RoundTrip(req)
	if err == nil && resp.StatusCode >= 400 {
		d.status = resp.StatusCode
		now := time.Now()
		if delay := ParseRetryAfter(resp.Header, now); delay > 0 {
			d.RetryAt = now.Add(delay)
		}
	}
	return resp, err
}

// Normalize errors from integrations whose upstream retry policy treats HTTP
// 429 as permanent, and from the standard library's SMTP implementation.
func (d *Delivery) classify(v NotifyVerdict) NotifyVerdict {
	if v.Err() == nil {
		return v
	}
	var smtpErr *textproto.Error
	switch {
	case d.status == http.StatusTooManyRequests:
		return Retry(v.Delay(), errors.New("HTTP 429"), RateLimitedReason)
	case d.status >= 500:
		return Retry(v.Delay(), fmt.Errorf("HTTP %d", d.status), ServerErrorReason)
	case d.status == http.StatusUnauthorized || d.status == http.StatusForbidden:
		return Unrecoverable(fmt.Errorf("HTTP %d", d.status), AuthErrorReason)
	case errors.As(v.Err(), &smtpErr):
		err := fmt.Errorf("SMTP %d", smtpErr.Code)
		switch {
		case smtpErr.Code/100 == 4:
			return Retry(0, err, ServerErrorReason)
		case smtpErr.Code == 530 || smtpErr.Code == 534 || smtpErr.Code == 535:
			return Unrecoverable(err, AuthErrorReason)
		case smtpErr.Code/100 == 5:
			return Unrecoverable(err, ConfigErrorReason)
		}
	}
	return v
}

// WithDeliveryRecorder preserves upstream notification events on managed receivers.
func (i Integration) WithDeliveryRecorder(recorder eventrecorder.Recorder) Integration {
	i.recorder = recorder
	return i
}

// Receipt queries or cancels a previously accepted emergency notification.
func (i Integration) Receipt(ctx context.Context, id string, cancel bool) (bool, bool, error) {
	n, ok := i.notifier.(interface {
		Receipt(context.Context, string, bool) (bool, bool, error)
	})
	if !ok {
		return false, false, errors.New("integration does not support receipts")
	}
	return n.Receipt(ctx, id, cancel)
}

// WithDeliveryStages overrides only the receiver stage of selected routes.
// Alertmanager's normal inhibition, active time and silence checks run first.
func (pb PipelineBuilder) WithDeliveryStages(stages map[string]Stage) *PipelineBuilder {
	pb.deliveryStages = stages
	return &pb
}

// DeliveryMetrics returns the existing metrics shared by all delivery stages.
func (pb *PipelineBuilder) DeliveryMetrics() *Metrics { return pb.metrics }

// ObserveDelivery records one provider attempt in the existing upstream series.
func (m *Metrics) ObserveDelivery(integration, receiver string, verdict NotifyVerdict, elapsed time.Duration) {
	labels := []string{integration}
	if m.ff.EnableReceiverNamesInMetrics() {
		labels = append(labels, receiver)
	}
	m.numNotifications.WithLabelValues(labels...).Inc()
	m.numNotificationRequestsTotal.WithLabelValues(labels...).Inc()
	m.notificationLatencySeconds.WithLabelValues(labels...).Observe(elapsed.Seconds())
	if verdict.Err() != nil {
		m.numNotificationRequestsFailedTotal.WithLabelValues(labels...).Inc()
		m.numTotalFailedNotifications.WithLabelValues(append(labels, verdict.Reason().String())...).Inc()
	}
}
