// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/prometheus/common/model"
)

// DeliveryBackoff overrides selected values inherited from the global policy.
// Pointers distinguish omitted values from explicit false or zero jitter.
type DeliveryBackoff struct {
	Enabled           *bool           `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	InitialInterval   *model.Duration `yaml:"initial_interval,omitempty" json:"initial_interval,omitempty"`
	MaxInterval       *model.Duration `yaml:"max_interval,omitempty" json:"max_interval,omitempty"`
	Multiplier        *float64        `yaml:"multiplier,omitempty" json:"multiplier,omitempty"`
	Jitter            *float64        `yaml:"jitter,omitempty" json:"jitter,omitempty"`
	RespectRetryAfter *bool           `yaml:"respect_retry_after,omitempty" json:"respect_retry_after,omitempty"`
}

// BackoffPolicy is a fully resolved policy for one integration.
type BackoffPolicy struct {
	Enabled, RespectRetryAfter   bool
	InitialInterval, MaxInterval time.Duration
	Multiplier, Jitter           float64
}

// EffectiveBackoff resolves overrides in order. An absent policy preserves
// upstream behaviour except for explicit chains, which opt in by definition.
func EffectiveBackoff(chained bool, overrides ...*DeliveryBackoff) BackoffPolicy {
	p := BackoffPolicy{Enabled: chained, InitialInterval: 30 * time.Second, MaxInterval: time.Hour, Multiplier: 2, Jitter: 0.1, RespectRetryAfter: true}
	for _, o := range overrides {
		if o == nil {
			continue
		}
		p.Enabled = o.Enabled == nil || *o.Enabled
		if o.InitialInterval != nil {
			p.InitialInterval = time.Duration(*o.InitialInterval)
		}
		if o.MaxInterval != nil {
			p.MaxInterval = time.Duration(*o.MaxInterval)
		}
		if o.Multiplier != nil {
			p.Multiplier = *o.Multiplier
		}
		if o.Jitter != nil {
			p.Jitter = *o.Jitter
		}
		if o.RespectRetryAfter != nil {
			p.RespectRetryAfter = *o.RespectRetryAfter
		}
	}
	return p
}

func (p BackoffPolicy) validate() error {
	switch {
	case p.InitialInterval <= 0:
		return errors.New("initial_interval must be positive")
	case p.MaxInterval < p.InitialInterval:
		return errors.New("max_interval must be at least initial_interval")
	case math.IsInf(p.Multiplier, 0) || math.IsNaN(p.Multiplier) || p.Multiplier < 1:
		return errors.New("multiplier must be finite and at least 1")
	case math.IsNaN(p.Jitter) || p.Jitter < 0 || p.Jitter > 1:
		return errors.New("jitter must be between 0 and 1")
	}
	return nil
}

// ChainConfig delivers to named integrations in priority order.
type ChainConfig struct {
	RepeatOrdinary  bool            `yaml:"repeat_ordinary,omitempty" json:"repeat_ordinary,omitempty"`
	Steps           []ChainStep     `yaml:"steps" json:"steps"`
	Acknowledgement Acknowledgement `yaml:"acknowledgement,omitempty" json:"acknowledgement,omitempty"`
}

// ChainStep bounds a single provider attempt.
type ChainStep struct {
	Receiver string         `yaml:"receiver" json:"receiver"`
	Timeout  model.Duration `yaml:"timeout" json:"timeout"`
}

// UnmarshalYAML supplies the default attempt timeout.
func (s *ChainStep) UnmarshalYAML(unmarshal func(any) error) error {
	type plain ChainStep
	*s = ChainStep{Timeout: model.Duration(5 * time.Second)}
	return unmarshal((*plain)(s))
}

// Acknowledgement controls reminders after a provider accepts the notification.
type Acknowledgement struct {
	Required       bool           `yaml:"required" json:"required"`
	RepeatInterval model.Duration `yaml:"repeat_interval,omitempty" json:"repeat_interval,omitempty"`
}

// UnmarshalYAML supplies a default reminder interval for acknowledgement chains.
func (a *Acknowledgement) UnmarshalYAML(unmarshal func(any) error) error {
	type plain Acknowledgement
	*a = Acknowledgement{RepeatInterval: model.Duration(time.Hour)}
	return unmarshal((*plain)(a))
}

// Count all integration slices in the upstream schema without instantiating
// network clients. All integration configs embed the send_resolved policy.
func (r Receiver) integrations() (count int, resolved bool) {
	v := reflect.ValueOf(r)
	for i := range v.NumField() {
		f := v.Field(i)
		if f.Kind() != reflect.Slice || !strings.HasSuffix(v.Type().Field(i).Name, "Configs") {
			continue
		}
		count += f.Len()
		if f.Len() == 1 && !f.Index(0).IsNil() {
			if cfg, ok := reflect.TypeAssert[interface{ SendResolved() bool }](f.Index(0)); ok {
				resolved = cfg.SendResolved()
			}
		}
	}
	return count, resolved
}

func (c *Config) validateDelivery() error {
	if err := EffectiveBackoff(false, c.Global.DeliveryBackoff).validate(); err != nil {
		return fmt.Errorf("global delivery_backoff: %w", err)
	}
	byName := make(map[string]Receiver, len(c.Receivers))
	for _, rcv := range c.Receivers {
		byName[rcv.Name] = rcv
		if err := EffectiveBackoff(false, c.Global.DeliveryBackoff, rcv.DeliveryBackoff).validate(); err != nil {
			return fmt.Errorf("receiver %q delivery_backoff: %w", rcv.Name, err)
		}
	}
	for _, rcv := range c.Receivers {
		if rcv.Chain == nil {
			continue
		}
		if n, _ := rcv.integrations(); n != 0 {
			return fmt.Errorf("receiver %q cannot combine chain and integrations", rcv.Name)
		}
		if len(rcv.Chain.Steps) == 0 {
			return fmt.Errorf("chain %q needs at least one step", rcv.Name)
		}
		if rcv.Chain.RepeatOrdinary && rcv.Chain.Acknowledgement.Required {
			return fmt.Errorf("chain %q cannot combine repeat_ordinary with required acknowledgement", rcv.Name)
		}
		if a := rcv.Chain.Acknowledgement; a.Required && a.RepeatInterval <= 0 {
			return fmt.Errorf("chain %q acknowledgement repeat_interval must be positive", rcv.Name)
		}
		seen := map[string]bool{}
		var sendResolved bool
		var budget time.Duration
		for i, s := range rcv.Chain.Steps {
			leaf, ok := byName[s.Receiver]
			switch {
			case !ok:
				return fmt.Errorf("chain %q references undefined receiver %q", rcv.Name, s.Receiver)
			case leaf.Chain != nil:
				return fmt.Errorf("chain %q cannot reference another chain or itself (%q)", rcv.Name, s.Receiver)
			case seen[s.Receiver]:
				return fmt.Errorf("chain %q repeats receiver %q", rcv.Name, s.Receiver)
			case s.Timeout <= 0:
				return fmt.Errorf("chain %q step %q timeout must be positive", rcv.Name, s.Receiver)
			}
			if time.Duration(s.Timeout) > math.MaxInt64-time.Second-budget {
				return fmt.Errorf("chain %q total timeout exceeds supported duration", rcv.Name)
			}
			budget += time.Duration(s.Timeout)
			seen[s.Receiver] = true
			n, resolved := leaf.integrations()
			if n != 1 {
				return fmt.Errorf("chain %q requires exactly one integration in receiver %q", rcv.Name, s.Receiver)
			}
			if i > 0 && resolved != sendResolved {
				return fmt.Errorf("chain %q steps must agree on send_resolved", rcv.Name)
			}
			sendResolved = resolved
			if err := EffectiveBackoff(true, c.Global.DeliveryBackoff, rcv.DeliveryBackoff, leaf.DeliveryBackoff).validate(); err != nil {
				return fmt.Errorf("chain %q step %q delivery_backoff: %w", rcv.Name, s.Receiver, err)
			}
		}
	}
	return nil
}

// UsesPersistentDelivery reports whether this configuration opts in to NG state.
func (c *Config) UsesPersistentDelivery() bool {
	for _, r := range c.Receivers {
		if r.Chain != nil || EffectiveBackoff(false, c.Global.DeliveryBackoff, r.DeliveryBackoff).Enabled {
			return true
		}
	}
	return false
}

// DeliveryRevision detects a changed configuration, including rotated credentials
// in mounted Pushover and SMTP secret files. Only the digest enters private state.
func (c *Config) DeliveryRevision(r Receiver) string {
	h := sha256.New()
	h.Write([]byte(c.original))
	add := func(path string) {
		if path == "" {
			return
		}
		if value := deliveryFile(path); value != "" {
			sum := sha256.Sum256([]byte(value))
			h.Write(sum[:])
		}
	}
	for _, p := range r.PushoverConfigs {
		add(p.TokenFile)
		add(p.UserKeyFile)
	}
	for _, e := range r.EmailConfigs {
		add(e.AuthPasswordFile)
		add(e.AuthSecretFile)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// deliveryFile reads only small regular secrets while preparing a reload.
// Providers still read the actual credentials at delivery time.
func deliveryFile(path string) string {
	if path == "" {
		return ""
	}
	const limit = 1 << 20
	if stat, err := os.Stat(path); err != nil || !stat.Mode().IsRegular() || stat.Size() > limit {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(b) > limit {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// PushoverQuotaKey lets independent leaves sharing an app token observe a
// common reset deadline. Dynamic templates do not have a stable account key.
func (r Receiver) PushoverQuotaKey(index int) string {
	p := r.PushoverConfigs[index]
	token := string(p.Token)
	if token == "" {
		token = deliveryFile(p.TokenFile)
	}
	if token == "" || strings.Contains(token, "{{") {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(token)))
}
