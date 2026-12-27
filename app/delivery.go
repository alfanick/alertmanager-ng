// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package app

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/prometheus/alertmanager/config"
	"github.com/prometheus/alertmanager/notify"
	"github.com/prometheus/alertmanager/notify/chain"
)

// Activate chain dependencies even when no route names a leaf directly.
// Validate deployment-specific requirements before touching live components.
func (r *reloader) activateDelivery(conf *config.Config, active map[string]struct{}) error {
	if !conf.UsesPersistentDelivery() {
		return nil
	}
	if r.peer != nil || r.ngStore == nil {
		return errors.New("chain and delivery_backoff require single-instance mode (--cluster.listen-address=)")
	}
	for _, rcv := range conf.Receivers {
		if rcv.Chain == nil {
			continue
		}
		if rcv.Chain.Acknowledgement.Required {
			base, err := url.Parse(r.ngBaseURL)
			if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
				return fmt.Errorf("chain %q with acknowledgement requires a private HTTPS --ng.ack-base-url", rcv.Name)
			}
		}
		if _, ok := active[rcv.Name]; ok {
			for _, step := range rcv.Chain.Steps {
				active[step.Receiver] = struct{}{}
			}
		}
	}
	return nil
}

func (r *reloader) deliveryStages(conf *config.Config, receivers map[string][]notify.Integration) (map[string]notify.Stage, error) {
	if !conf.UsesPersistentDelivery() {
		return nil, nil
	}
	targets := make(map[string]config.Receiver, len(conf.Receivers))
	for _, rcv := range conf.Receivers {
		targets[rcv.Name] = rcv
	}
	stages := map[string]notify.Stage{}
	for name, integrations := range receivers {
		rcv := targets[name]
		policy := chain.Policy{Name: name, Log: r.notificationLog, Metrics: r.pipelineBuilder.DeliveryMetrics()}
		if c := rcv.Chain; c != nil {
			policy.RepeatOrdinary = c.RepeatOrdinary
			if c.Acknowledgement.Required {
				policy.RepeatInterval = time.Duration(c.Acknowledgement.RepeatInterval)
				policy.AckURL = strings.TrimRight(r.ngBaseURL, "/") + "/ng/ack"
			}
			for _, s := range c.Steps {
				leaf := targets[s.Receiver]
				list := receivers[s.Receiver]
				if len(list) != 1 {
					return nil, fmt.Errorf("chain %q requires one integration in receiver %q", name, s.Receiver)
				}
				b := config.EffectiveBackoff(true, conf.Global.DeliveryBackoff, rcv.DeliveryBackoff, leaf.DeliveryBackoff)
				policy.Steps = append(policy.Steps, r.deliveryStep(conf, leaf, leaf.Name, list[0], time.Duration(s.Timeout), b))
			}
			stages[name] = r.ngStore.NewStage(policy)
			continue
		}
		b := config.EffectiveBackoff(false, conf.Global.DeliveryBackoff, rcv.DeliveryBackoff)
		if !b.Enabled || len(integrations) == 0 {
			continue
		}
		// A standalone receiver still fans out and uses the route's
		// repeat_interval. Each integration has independent delivery state.
		policy.RepeatOrdinary = true
		var fanout notify.FanoutStage
		for _, integration := range integrations {
			if len(integrations) > 1 {
				policy.Name = name + "/" + integration.String()
			}
			policy.Steps = []chain.Step{r.deliveryStep(conf, rcv, policy.Name, integration, notify.MinTimeout, b)}
			fanout = append(fanout, r.ngStore.NewStage(policy))
		}
		stages[name] = fanout
	}
	return stages, nil
}

func (r *reloader) deliveryStep(conf *config.Config, rcv config.Receiver, name string, integration notify.Integration, timeout time.Duration, b config.BackoffPolicy) chain.Step {
	step := chain.Step{
		Name: name, Revision: conf.DeliveryRevision(rcv),
		Integration: integration.WithDeliveryRecorder(r.eventRecorder), Timeout: timeout,
		Backoff: chain.Backoff{
			Disabled: !b.Enabled, InitialInterval: b.InitialInterval, MaxInterval: b.MaxInterval,
			Multiplier: b.Multiplier, Jitter: b.Jitter, RespectRetryAfter: b.RespectRetryAfter,
		},
	}
	if integration.Name() == "pushover" {
		step.Receipt = integration.Receipt
		step.QuotaKey = rcv.PushoverQuotaKey(integration.Index())
	}
	return step
}
