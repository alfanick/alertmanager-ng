// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package chain

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
)

type metrics struct {
	s                                                                   *Store
	reg                                                                 prometheus.Registerer
	attempts, failures, fallback                                        *prometheus.CounterVec
	consecutive, backoff, next, cooldown, pending, acknowledgements, up *prometheus.Desc
}

func newMetrics(s *Store) *metrics {
	counter := func(name, help string, labels ...string) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "alertmanager_ng", Name: name, Help: help}, labels)
	}
	gauge := func(name, help string, labels ...string) *prometheus.Desc {
		return prometheus.NewDesc("alertmanager_ng_"+name, help, labels, nil)
	}
	return &metrics{
		s:                s,
		attempts:         counter("delivery_attempts_total", "Outbound submissions by destination.", "receiver"),
		failures:         counter("delivery_failures_total", "Failed outbound submissions by destination and failure category.", "receiver", "reason"),
		fallback:         counter("delivery_fallbacks_total", "Submissions accepted by a secondary destination.", "receiver"),
		consecutive:      gauge("receiver_consecutive_failures", "Consecutive failed submissions.", "receiver"),
		backoff:          gauge("receiver_backoff_seconds", "Last computed retry delay, including any provider wait.", "receiver"),
		next:             gauge("receiver_next_retry_timestamp_seconds", "Earliest permitted retry time, or zero when unscheduled.", "receiver"),
		cooldown:         gauge("receiver_cooldown", "One when submissions are temporarily suspended or permanently blocked.", "receiver"),
		pending:          gauge("pending_notifications", "Alert occurrences awaiting a successful submission."),
		acknowledgements: gauge("pending_acknowledgements", "Delivered occurrences awaiting acknowledgement."),
		up:               gauge("delivery_store_up", "One if the delivery journal could be read."),
	}
}

func (m *metrics) Describe(ch chan<- *prometheus.Desc) {
	m.attempts.Describe(ch)
	m.failures.Describe(ch)
	m.fallback.Describe(ch)
	for _, d := range []*prometheus.Desc{m.consecutive, m.backoff, m.next, m.cooldown, m.pending, m.acknowledgements, m.up} {
		ch <- d
	}
}

func (m *metrics) Collect(ch chan<- prometheus.Metric) {
	m.attempts.Collect(ch)
	m.failures.Collect(ch)
	m.fallback.Collect(ch)
	emit := func(d *prometheus.Desc, v float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(d, prometheus.GaugeValue, v, labels...)
	}
	st, err := m.s.snapshot(context.Background(), false)
	if err != nil {
		emit(m.up, 0)
		return
	}
	emit(m.up, 1)
	emit(m.pending, float64(st.PendingNotifications))
	emit(m.acknowledgements, float64(st.PendingAcknowledgements))
	now := m.s.now()
	for _, r := range st.Receivers {
		var next, cooldown float64
		if r.NextRetry != nil {
			next = float64(r.NextRetry.Unix())
		}
		if r.Blocked || r.NextRetry != nil && r.NextRetry.After(now) {
			cooldown = 1
		}
		emit(m.consecutive, float64(r.ConsecutiveFailures), r.Receiver)
		emit(m.backoff, r.delay.Seconds(), r.Receiver)
		emit(m.next, next, r.Receiver)
		emit(m.cooldown, cooldown, r.Receiver)
	}
}
