// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

package chain

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	randv2 "math/rand/v2"
	"strconv"
	"time"

	"github.com/prometheus/alertmanager/alert"
	"github.com/prometheus/alertmanager/nflog"
	"github.com/prometheus/alertmanager/nflog/nflogpb"
	"github.com/prometheus/alertmanager/notify"
)

// Backoff is the fully resolved retry policy for a destination.
type Backoff struct {
	InitialInterval, MaxInterval time.Duration
	Multiplier, Jitter           float64
	RespectRetryAfter, Disabled  bool
}

// Step wraps one upstream integration. Name identifies the same destination
// across multiple chains. Revision changes unblock fixed credentials.
type Step struct {
	// QuotaKey is the opaque digest of an account-level quota scope.
	// It is never exposed on logs, metrics or status endpoints.
	QuotaKey       string
	Name, Revision string
	Integration    notify.Integration
	Timeout        time.Duration
	Backoff        Backoff
	Receipt        func(ctx context.Context, id string, cancel bool) (acked, expired bool, err error)
}

// Policy describes one chain or one standalone destination. A positive
// RepeatInterval requires acknowledgement. Standalone integrations retain
// their normal route repeat interval when RepeatOrdinary is true.
type Policy struct {
	Name, AckURL   string
	Steps          []Step
	RepeatInterval time.Duration
	RepeatOrdinary bool
	Metrics        *notify.Metrics
	Log            notify.NotificationLog
}

type stage struct {
	*Store
	Policy
}

// NewStage binds a validated policy to this process's delivery journal.
func (s *Store) NewStage(policy Policy) notify.Stage {
	return &stage{s, policy}
}

type wakeKey struct{}

// WithWakeup requests another dispatch for the next retry or reminder. The
// dispatcher always reapplies live suppression before entering this stage.
func WithWakeup(ctx context.Context, fn func(time.Time)) context.Context {
	return context.WithValue(ctx, wakeKey{}, fn)
}

type schedule struct{ next time.Time }

func (s *schedule) add(t time.Time) {
	if !t.IsZero() && (s.next.IsZero() || t.Before(s.next)) {
		s.next = t
	}
}

type pendingError struct{ at time.Time }

func (e pendingError) Error() string      { return "delivery pending: no destination accepted notification" }
func (e pendingError) RetryAt() time.Time { return e.at }

type item struct {
	slot, id string
	a        *alert.Alert
}

type batch struct {
	// Call the previous owner first on a repeat and exclusively on a resolution.
	owner    string
	resolved bool
}

// Exec processes the current, unmuted alerts. The dispatcher maintains the
// live alert set. Its replays populate the journal after a restart without
// persisting sensitive alert payloads or bypassing current inhibition rules.
func (s *stage) Exec(ctx context.Context, _ *slog.Logger, alerts ...*alert.Alert) (context.Context, []*alert.Alert, error) {
	if len(alerts) == 0 {
		return ctx, nil, nil
	}
	gkey, ok := notify.GroupKey(ctx)
	if !ok {
		return ctx, nil, errors.New("group key missing")
	}
	scope := notify.Key(s.Name + "\x00" + gkey).Hash()
	unlock, err := s.lock(ctx, "group:"+scope)
	if err != nil {
		return ctx, nil, err
	}
	defer unlock()
	var wake schedule
	defer func() {
		if f, ok := ctx.Value(wakeKey{}).(func(time.Time)); ok && !wake.next.IsZero() {
			f(wake.next)
		}
	}()
	items := make([]item, 0, len(alerts))
	seen := make(map[string]bool, len(alerts))
	for _, a := range alerts {
		slot := fmt.Sprintf("%s:%016x:", scope, uint64(a.Fingerprint()))
		id := slot + strconv.FormatInt(a.StartsAt.UnixNano(), 10)
		if !seen[id] {
			items = append(items, item{slot, id, a})
			seen[id] = true
		}
	}
	now := s.now()
	if err = s.observe(ctx, scope, items, now); err != nil {
		return ctx, nil, err
	}
	groups := map[batch][]item{}
	held, err := s.due(ctx, items, groups, &wake)
	if err != nil {
		return ctx, nil, err
	}
	// A slow receipt status endpoint must not use the dispatcher's budget
	// before a new alarm has had its first chance at delivery.
	pending := false
	if fresh := groups[batch{}]; len(fresh) > 0 {
		done, err := s.deliver(ctx, gkey, batch{}, fresh, &wake)
		if err != nil {
			return ctx, nil, err
		}
		pending = !done
		delete(groups, batch{})
	}
	cancelling, err := s.receipts(ctx, scope, &wake)
	if err != nil {
		return ctx, nil, err
	}
	// A receipt that just expired can require a renewal on this same tick.
	if _, err = s.due(ctx, held, groups, &wake); err != nil {
		return ctx, nil, err
	}
	for k, group := range groups {
		done, err := s.deliver(ctx, gkey, k, group, &wake)
		if err != nil {
			return ctx, nil, err
		}
		if !done {
			pending = true
		}
	}
	if pending || cancelling {
		return ctx, nil, pendingError{wake.next}
	}
	return ctx, alerts, nil
}

func (s *stage) observe(ctx context.Context, scope string, items []item, now time.Time) error {
	return s.write(ctx, func(tx *sql.Tx) error {
		for _, v := range items {
			if !v.a.ResolvedAt(now) {
				result, err := tx.Exec(`INSERT INTO occurrence(id,scope,seen) VALUES(?,?,?)
       ON CONFLICT(id) DO UPDATE SET seen=excluded.seen WHERE occurrence.seen<?`, v.id, scope, now.UnixNano(), now.Add(-time.Hour).UnixNano())
				if err != nil {
					return err
				}
				changed, err := result.RowsAffected()
				if err != nil {
					return err
				}
				if changed > 0 {
					// The dispatcher keeps one alert per label fingerprint. A
					// quick refire can replace an older resolved occurrence
					// before its resolution reached us. Invalidate its links
					// and allow cancellation of its outstanding receipt.
					if _, err = tx.Exec("UPDATE occurrence SET resolving=1,resolved=1,pending=0 WHERE id GLOB ? AND id!=? AND resolved=0", v.slot+"*", v.id); err != nil {
						return err
					}
				}
				continue
			}
			// A resolution without a delivered firing notification needs no message.
			_, err := tx.Exec(`UPDATE occurrence SET resolving=1,seen=?,
       resolved=(owner='' OR ?),pending=(owner!='' AND ?) WHERE id=? AND resolved=0`,
				now.UnixNano(), !s.Steps[0].Integration.SendResolved(), s.Steps[0].Integration.SendResolved(), v.id)
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec("DELETE FROM confirmation WHERE created<?", now.Add(-7*24*time.Hour).UnixNano()); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM occurrence WHERE seen<?", now.Add(-7*24*time.Hour).UnixNano())
		return err
	})
}

func (s *stage) due(ctx context.Context, items []item, groups map[batch][]item, wake *schedule) ([]item, error) {
	var held []item
	now := s.now()
	for _, v := range items {
		var owner, receipt string
		var acked, resolving, resolved bool
		var sent int64
		err := s.db.QueryRowContext(ctx, `SELECT owner,acked,resolving,resolved,sent,receipt
   FROM occurrence WHERE id=?`, v.id).Scan(&owner, &acked, &resolving, &resolved, &sent, &receipt)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if resolved {
			continue
		}
		k := batch{owner: owner, resolved: resolving}
		if owner != "" && !resolving {
			if acked {
				continue
			}
			if receipt != "" {
				held = append(held, v)
				continue
			}
			interval := s.RepeatInterval
			if s.RepeatOrdinary {
				interval, _ = notify.RepeatInterval(ctx)
			}
			if interval <= 0 {
				continue
			}
			deadline := time.Unix(0, sent).Add(interval)
			if deadline.After(now) {
				wake.add(deadline)
				continue
			}
		}
		groups[k] = append(groups[k], v)
	}
	return held, nil
}

func (s *stage) deliver(ctx context.Context, gkey string, k batch, items []item, wake *schedule) (bool, error) {
	var retry schedule
	steps := s.Steps
	if k.owner != "" {
		idx := -1
		for i, step := range steps {
			if step.Name == k.owner {
				idx = i
				break
			}
		}
		if idx < 0 {
			return false, errors.New("previously accepting chain destination no longer configured")
		}
		// Never escalate because of a missing acknowledgement. A renewal
		// rejection may continue to a later step in the chain.
		if k.resolved {
			steps = steps[idx : idx+1]
		} else {
			steps = steps[idx:]
		}
	}
	for i, step := range steps {
		ok, err := s.try(ctx, gkey, k, items, step, i > 0, &retry, wake)
		if err != nil {
			return false, err
		}
		if ok {
			return true, nil
		}
	}
	wake.add(retry.next)
	if k.owner != "" && !k.resolved {
		// This occurrence already had a successful delivery but its latest
		// reminder is now pending. A concurrent acknowledgement wins.
		err := s.write(ctx, func(tx *sql.Tx) error {
			for _, it := range items {
				if _, err := tx.Exec("UPDATE occurrence SET pending=1 WHERE id=? AND acked=0 AND pending=0", it.id); err != nil {
					return err
				}
			}
			return nil
		})
		return false, err
	}
	return false, nil
}

func (s *stage) try(ctx context.Context, gkey string, k batch, items []item, step Step, fallback bool, retry, wake *schedule) (bool, error) {
	unlock, err := s.lock(ctx, "receiver:"+step.Name)
	if err != nil {
		return false, err
	}
	defer unlock()
	if step.QuotaKey != "" {
		// Different receivers can share one Pushover application. Serialize
		// submissions to that application until the quota headers are committed.
		release, err := s.lock(ctx, "quota:"+step.QuotaKey)
		if err != nil {
			return false, err
		}
		defer release()
		var until int64
		if err = s.db.QueryRowContext(ctx, "SELECT coalesce(max(next_try),0) FROM destination WHERE reason='quota' AND quota_key=?", step.QuotaKey).Scan(&until); err != nil {
			return false, err
		}
		if until > s.now().UnixNano() {
			retry.add(time.Unix(0, until))
			return false, nil
		}
	}
	var blocked bool
	var rev string
	var next int64
	var failures int
	err = s.db.QueryRowContext(ctx, "SELECT next_try,blocked,revision,failures FROM destination WHERE name=?", step.Name).Scan(&next, &blocked, &rev, &failures)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if blocked && rev == step.Revision {
		return false, nil
	}
	if next > s.now().UnixNano() {
		retry.add(time.Unix(0, next))
		return false, nil
	}
	if blocked {
		failures = 0
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}

	// Re-check an acknowledgement that may have arrived while waiting for the
	// destination gate. The receipt is scoped to exactly these occurrences.
	if k.owner != "" && !k.resolved && s.RepeatInterval > 0 {
		filtered := make([]item, 0, len(items))
		for _, it := range items {
			var acked bool
			if err = s.db.QueryRowContext(ctx, "SELECT acked FROM occurrence WHERE id=?", it.id).Scan(&acked); err != nil {
				return false, err
			}
			if !acked {
				filtered = append(filtered, it)
			}
		}
		items = filtered
		if len(items) == 0 {
			return true, nil
		}
	}
	as := make([]*alert.Alert, len(items))
	for i, it := range items {
		as[i] = it.a
	}
	var token string
	d := &notify.Delivery{}
	if s.RepeatInterval > 0 && !k.resolved && s.AckURL != "" {
		var raw [32]byte
		rand.Read(raw[:])
		token = base64.RawURLEncoding.EncodeToString(raw[:])
		d.AckURL = s.AckURL + "#" + token
	}
	reason := notify.ReasonFirstNotification
	if k.resolved {
		reason = notify.ReasonAllAlertsResolved
	} else if k.owner != "" {
		reason = notify.ReasonRepeatIntervalElapsed
	}
	ctx = notify.WithNotificationReason(ctx, reason)
	ctx = notify.WithDelivery(ctx, d)
	// Keep each provider's own threading metadata isolated, including for
	// integrations reused by multiple logical chains.
	receiver := &nflogpb.Receiver{GroupName: s.Name, Integration: "chain:" + step.Name + ":" + step.Integration.Name(), Idx: uint32(step.Integration.Index())}
	var entry *nflogpb.Entry
	if s.Log != nil {
		records, e := s.Log.Query(nflog.QGroupKey(gkey), nflog.QReceiver(receiver))
		if e != nil && !errors.Is(e, nflog.ErrNotFound) {
			return false, e
		}
		if len(records) > 0 {
			entry = records[0]
		}
	}
	state := nflog.NewStore(entry)
	ctx = notify.WithNflogStore(ctx, state)
	attempt, cancel := context.WithTimeout(ctx, step.Timeout)
	started := s.now()
	result := step.Integration.Notify(attempt, as...)
	cancel()
	now := s.now()
	if s.Metrics != nil {
		s.Metrics.ObserveDelivery(step.Integration.Name(), s.Name, result, now.Sub(started))
	}
	s.metrics.attempts.WithLabelValues(step.Name).Inc()
	if result.Err() != nil && ctx.Err() != nil {
		return false, ctx.Err()
	}

	// Commit the result even when the parent deadline expires during a
	// successful request. Never hold a database transaction over the network.
	err = s.outcome(context.WithoutCancel(ctx), step, k, items, token, now, result, d, failures, retry, wake)
	if err != nil {
		return false, err
	}
	if result.Err() != nil {
		s.metrics.failures.WithLabelValues(step.Name, result.Reason().String()).Inc()
		return false, nil
	}
	if fallback {
		s.metrics.fallback.WithLabelValues(step.Name).Inc()
	}
	if s.Log != nil {
		fps := make([]uint64, len(as))
		for i, a := range as {
			fps[i] = uint64(a.Fingerprint())
		}
		firing, resolved := fps, []uint64(nil)
		if k.resolved {
			firing, resolved = nil, fps
		}
		if err = s.Log.Log(receiver, gkey, firing, resolved, nil, state, 7*24*time.Hour); err != nil {
			return false, err
		}
	}
	return true, nil
}

// delay caps the local policy, including jitter. A provider-specified floor
// is applied separately, and may exceed the operator's local maximum.
func (p Backoff) delay(failures int) time.Duration {
	if p.Disabled {
		return 0
	}
	n := float64(p.InitialInterval) * math.Pow(p.Multiplier, float64(failures-1))
	n *= 1 + (2*randv2.Float64()-1)*p.Jitter
	if n >= float64(p.MaxInterval) {
		return p.MaxInterval
	}
	return max(time.Nanosecond, time.Duration(n))
}

func (s *stage) outcome(ctx context.Context, step Step, k batch, items []item, token string, now time.Time, result notify.NotifyVerdict, d *notify.Delivery, failures int, retry, wake *schedule) error {
	failed := result.Err() != nil
	var next int64
	var delay time.Duration
	var blocked bool
	var reason string
	if failed {
		failures++
		reason = result.Reason().String()
		blocked = result.Reason() == notify.AuthErrorReason || result.Reason() == notify.ConfigErrorReason
		if !blocked {
			delay = step.Backoff.delay(failures)
			if step.Backoff.RespectRetryAfter {
				delay = max(delay, result.Delay(), d.RetryAt.Sub(now))
			}
			if step.Integration.Name() == "pushover" {
				delay = max(delay, 5*time.Second)
			}
		}
	} else {
		failures = 0
	}
	if d.Quota && d.RetryAt.After(now) {
		delay = d.RetryAt.Sub(now)
		reason = "quota"
		blocked = false
	}
	if delay > 0 {
		next = now.Add(delay).UnixNano()
		if failed {
			retry.add(now.Add(delay))
		}
	}
	return s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO destination(name,revision,quota_key,failures,reason,blocked,last_ok,next_try,delay)
      VALUES(?,?,?,?,?,?,?,?,?)
      ON CONFLICT(name) DO UPDATE SET revision=excluded.revision, quota_key=excluded.quota_key, failures=excluded.failures,
      reason=excluded.reason, blocked=excluded.blocked,
      last_ok=CASE WHEN excluded.last_ok=0 THEN destination.last_ok ELSE excluded.last_ok END,
      next_try=excluded.next_try, delay=excluded.delay`, step.Name, step.Revision, step.QuotaKey, failures, reason, blocked, ifSent(!failed, now), next, delay)
		if err != nil {
			return err
		}
		if failed {
			return record(tx, now, s.Name, step.Name, "failed", reason, len(items))
		}
		action := "accepted"
		if k.resolved {
			action = "resolved"
		} else if k.owner != "" {
			action = "reminded"
		}
		requireAck := s.RepeatInterval > 0 && !k.resolved
		var expiry, poll int64
		if requireAck && d.Receipt != "" {
			if !d.ReceiptExpiresAt.IsZero() {
				expiry = d.ReceiptExpiresAt.UnixNano()
			}
			t := nextPoll(now, expiry)
			poll = t.UnixNano()
			wake.add(t)
		} else if requireAck {
			wake.add(now.Add(s.RepeatInterval))
		}
		hash := sha256.Sum256([]byte(token))
		for _, it := range items {
			if k.resolved {
				_, err = tx.Exec("UPDATE occurrence SET pending=0,resolved=1 WHERE id=?", it.id)
			} else {
				_, err = tx.Exec(`UPDATE occurrence SET owner=?,sent=?,pending=0,requires_ack=?,receipt=?,expires=?,poll=? WHERE id=?`,
					step.Name, now.UnixNano(), requireAck, d.Receipt, expiry, poll, it.id)
			}
			if err != nil {
				return err
			}
			if token != "" {
				if _, err = tx.Exec("INSERT INTO confirmation VALUES(?,?,?)", hash[:], it.id, now.UnixNano()); err != nil {
					return err
				}
			}
		}
		return record(tx, now, s.Name, step.Name, action, reason, len(items))
	})
}

func ifSent(ok bool, now time.Time) int64 {
	if !ok {
		return 0
	}
	return now.UnixNano()
}

// We poll at most once per minute per emergency delivery, regardless of
// group flush frequency and number of occurrences sharing the receipt.
func nextPoll(now time.Time, expiry int64) time.Time {
	t := now.Add(time.Minute)
	if expiry > now.UnixNano() && expiry < t.UnixNano() {
		return maxTime(now.Add(5*time.Second), time.Unix(0, expiry))
	}
	return t
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

type receipt struct {
	id, owner        string
	poll, expiry     int64
	active, failures int
	cancelling       bool
}

// receipts processes each provider receipt once. Only cancel a multi-alert
// receipt when all its members have resolved or been acknowledged.
func (s *stage) receipts(ctx context.Context, scope string, wake *schedule) (bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT receipt,owner,min(poll),max(expires), max(poll_failures),max(cancelling),
    count(*) FILTER (WHERE resolving=0 AND acked=0) FROM occurrence
    WHERE scope=? AND receipt!='' GROUP BY receipt,owner`, scope)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var receipts []receipt
	for rows.Next() {
		var r receipt
		if err = rows.Scan(&r.id, &r.owner, &r.poll, &r.expiry, &r.failures, &r.cancelling, &r.active); err != nil {
			return false, err
		}
		receipts = append(receipts, r)
	}
	if err = rows.Err(); err != nil {
		return false, err
	}
	pending := false
	for _, r := range receipts {
		if err = s.check(ctx, scope, r, wake); err != nil {
			// Keep the group until cancellation succeeds or the provider's
			// retry window ends. New alarms can still be sent meanwhile.
			var retry pendingError
			if errors.As(err, &retry) {
				pending = true
				continue
			}
			return false, err
		}
	}
	return pending, nil
}

func (s *stage) check(ctx context.Context, scope string, r receipt, wake *schedule) error {
	now := s.now()
	cancel := r.active == 0
	if (!cancel || r.cancelling) && r.poll > now.UnixNano() {
		when := time.Unix(0, r.poll)
		wake.add(when)
		if cancel {
			return pendingError{when}
		}
		return nil
	}
	for _, step := range s.Steps {
		if step.Name != r.owner || step.Receipt == nil {
			continue
		}
		release, err := s.lock(ctx, "receiver:"+r.owner)
		if err != nil {
			return err
		}
		defer release()
		var acked, expired bool
		if cancel && r.expiry > 0 && now.UnixNano() >= r.expiry {
			expired = true
		} else {
			call, done := context.WithTimeout(ctx, step.Timeout)
			acked, expired, err = step.Receipt(call, r.id, cancel)
			done()
		}
		now = s.now()
		if err != nil || (!acked && !expired && !cancel) {
			// An unsuccessful receipt check cannot prove a page was missed. Keep
			// ownership at the provider and never send a backup just to poll again.
			next := nextPoll(now, r.expiry)
			failures := 0
			if err != nil {
				failures = r.failures + 1
				next = now.Add(max(time.Minute, step.Backoff.delay(failures)))
				if cancel && r.expiry > now.UnixNano() && next.UnixNano() > r.expiry {
					next = time.Unix(0, r.expiry)
				}
			}
			wake.add(next)
			_, e := s.db.ExecContext(ctx, "UPDATE occurrence SET poll=?,poll_failures=?,cancelling=? WHERE scope=? AND owner=? AND receipt=?", next.UnixNano(), failures, cancel, scope, r.owner, r.id)
			if e != nil {
				return e
			}
			if cancel && err != nil {
				return pendingError{next}
			}
			return nil
		}
		return s.write(ctx, func(tx *sql.Tx) error {
			_, e := tx.Exec(`UPDATE occurrence SET receipt='',poll=0,expires=0,poll_failures=0,cancelling=0,acked=(acked OR ?)
      WHERE scope=? AND owner=? AND receipt=?`, acked, scope, r.owner, r.id)
			if e != nil {
				return e
			}
			event := "expired"
			if acked {
				event = "acknowledged"
			} else if cancel {
				event = "cancelled"
			}
			return record(tx, now, s.Name, r.owner, event, "", r.active)
		})
	}
	return errors.New("emergency receipt handler missing")
}
