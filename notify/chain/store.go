// Copyright The Alertmanager NG Authors
// SPDX-License-Identifier: Apache-2.0

// Package chain persists per-destination cooldowns and per-occurrence
// delivery state for opt-in, single-instance Alertmanager NG receivers.
package chain

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	_ "modernc.org/sqlite" // Register the pure Go SQLite driver.
)

// Store belongs to the process and survives receiver reloads. Transactions
// never hold a SQLite connection while talking to a notification provider.
type Store struct {
	db      *sql.DB
	now     func() time.Time
	mu      sync.Mutex
	locks   map[string]*gate
	metrics *metrics
}

type gate struct {
	sem  chan struct{}
	refs int
}

// lock serializes a group dispatch or a single destination. Senders sharing a
// destination re-check its persisted cooldown after acquiring the gate, so a
// failing recovery probe cannot trigger a wave of concurrent retries.
func (s *Store) lock(ctx context.Context, key string) (func(), error) {
	s.mu.Lock()
	g := s.locks[key]
	if g == nil {
		g = &gate{sem: make(chan struct{}, 1)}
		s.locks[key] = g
	}
	g.refs++
	s.mu.Unlock()
	release := func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		g.refs--
		if g.refs == 0 {
			delete(s.locks, key)
		}
	}
	select {
	case g.sem <- struct{}{}:
		return func() { <-g.sem; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}

// All dates are UTC Unix nanoseconds. Store opaque IDs, never rendered bodies,
// recipient addresses, secrets or raw acknowledgement links. Provider receipts
// needed for polling are private and cleared after expiry or cancellation.
const schema = `
CREATE TABLE IF NOT EXISTS destination (
 name TEXT PRIMARY KEY, revision TEXT NOT NULL DEFAULT '', quota_key TEXT NOT NULL DEFAULT '',
 failures INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '',
 blocked INTEGER NOT NULL DEFAULT 0, last_ok INTEGER NOT NULL DEFAULT 0,
 next_try INTEGER NOT NULL DEFAULT 0, delay INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS occurrence (
 id TEXT PRIMARY KEY, scope TEXT NOT NULL, owner TEXT NOT NULL DEFAULT '',
 seen INTEGER NOT NULL, pending INTEGER NOT NULL DEFAULT 1,
 resolving INTEGER NOT NULL DEFAULT 0, resolved INTEGER NOT NULL DEFAULT 0,
 requires_ack INTEGER NOT NULL DEFAULT 0, acked INTEGER NOT NULL DEFAULT 0,
 sent INTEGER NOT NULL DEFAULT 0, receipt TEXT NOT NULL DEFAULT '',
 expires INTEGER NOT NULL DEFAULT 0, poll INTEGER NOT NULL DEFAULT 0,
 poll_failures INTEGER NOT NULL DEFAULT 0, cancelling INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS by_scope ON occurrence(scope);
CREATE INDEX IF NOT EXISTS by_seen ON occurrence(seen);
CREATE INDEX IF NOT EXISTS by_receipt ON occurrence(receipt) WHERE receipt != '';
CREATE TABLE IF NOT EXISTS confirmation (
 digest BLOB NOT NULL, occurrence_id TEXT NOT NULL REFERENCES occurrence(id) ON DELETE CASCADE,
 created INTEGER NOT NULL, PRIMARY KEY(digest,occurrence_id)
);
CREATE INDEX IF NOT EXISTS by_occurrence ON confirmation(occurrence_id);
CREATE INDEX IF NOT EXISTS by_created ON confirmation(created);
CREATE TABLE IF NOT EXISTS history (
 id INTEGER PRIMARY KEY, at INTEGER NOT NULL, chain TEXT NOT NULL, receiver TEXT NOT NULL,
 action TEXT NOT NULL, reason TEXT NOT NULL, count INTEGER NOT NULL
);
`

// Open opens or creates the private delivery journal at path.
func Open(path string, reg prometheus.Registerer) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty chain database path")
	}
	dsn := path
	if path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(abs, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err = file.Chmod(0o600); err != nil {
			_ = file.Close()
			return nil, err
		}
		if err = file.Close(); err != nil {
			return nil, err
		}
		u := url.URL{Scheme: "file", Path: abs, RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(FULL)"}
		dsn = u.String()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err = db.Exec("PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;" + schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("initialize delivery state: %w", err)
	}
	s := &Store{db: db, now: time.Now, locks: make(map[string]*gate)}
	s.metrics = newMetrics(s)
	if reg != nil {
		if err = reg.Register(s.metrics); err != nil {
			_ = db.Close()
			return nil, err
		}
		s.metrics.reg = reg
	}
	return s, nil
}

// Close flushes the database and releases registered collectors.
func (s *Store) Close() error {
	if s.metrics.reg != nil {
		s.metrics.reg.Unregister(s.metrics)
	}
	return s.db.Close()
}

func (s *Store) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func record(tx *sql.Tx, now time.Time, chain, receiver, action, reason string, count int) error {
	if _, err := tx.Exec("INSERT INTO history(at,chain,receiver,action,reason,count) VALUES(?,?,?,?,?,?)", now.UnixNano(), chain, receiver, action, reason, count); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM history WHERE id <= (SELECT max(id) FROM history)-500")
	return err
}

// Acknowledge confirms only live occurrences listed in a delivered message.
// GET requests and unknown, stale, or previously used tokens cannot confirm.
// Tokens are random 256-bit capabilities and only their digest is persisted.
func (s *Store) Acknowledge(ctx context.Context, token string) (bool, error) {
	if len(token) != 43 {
		return false, nil
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(b) != 32 {
		return false, nil
	}
	hash := sha256.Sum256([]byte(token))
	var n int64
	now := s.now()
	err = s.write(ctx, func(tx *sql.Tx) error {
		res, e := tx.Exec(`UPDATE occurrence SET acked=1,pending=0 WHERE resolved=0 AND resolving=0
      AND acked=0 AND requires_ack=1 AND id IN
      (SELECT occurrence_id FROM confirmation WHERE digest=? AND created>=?)`, hash[:], now.Add(-7*24*time.Hour).UnixNano())
		if e != nil {
			return e
		}
		n, e = res.RowsAffected()
		if e != nil || n == 0 {
			return e
		}
		return record(tx, now, "", "", "acknowledged", "", int(n))
	})
	return n > 0 && err == nil, err
}

// AcknowledgeAlert confirms the live occurrences of one alert in every chain that
// has delivered it. The caller must have authorized the request.
func (s *Store) AcknowledgeAlert(ctx context.Context, fingerprint uint64) (int, error) {
	var n int64
	now := s.now()
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, e := tx.Exec(`UPDATE occurrence SET acked=1,pending=0 WHERE resolved=0 AND resolving=0
      AND acked=0 AND requires_ack=1 AND sent!=0 AND id GLOB ?`, fmt.Sprintf("*:%016x:*", fingerprint))
		if e != nil {
			return e
		}
		n, e = res.RowsAffected()
		if e != nil || n == 0 {
			return e
		}
		return record(tx, now, "", "", "acknowledged", "", int(n))
	})
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// Recover clears a destination block on an explicit operator request.
func (s *Store) Recover(ctx context.Context, receiver string) error {
	release, err := s.lock(ctx, "receiver:"+receiver)
	if err != nil {
		return err
	}
	defer release()
	return s.write(ctx, func(tx *sql.Tx) error {
		result, err := tx.Exec("UPDATE destination SET blocked=0,failures=0,reason='',next_try=0,delay=0 WHERE name=?", receiver)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		return record(tx, s.now(), "", receiver, "recovered", "", 0)
	})
}

// Status provides a redacted summary safe for diagnostics.
type Status struct {
	Receivers               []ReceiverStatus `json:"receivers"`
	PendingNotifications    int              `json:"pending_notifications"`
	PendingAcknowledgements int              `json:"pending_acknowledgements"`
	History                 []Event          `json:"history"`
}

// ReceiverStatus records the persistent outcome at a named destination.
type ReceiverStatus struct {
	Receiver            string     `json:"receiver"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	Reason              string     `json:"reason"`
	Blocked             bool       `json:"blocked"`
	LastSuccess         *time.Time `json:"last_success,omitempty"`
	NextRetry           *time.Time `json:"next_retry,omitempty"`
	delay               time.Duration
}

// Event describes an operation without identifiers from individual alerts.
type Event struct {
	Time     time.Time `json:"time"`
	Chain    string    `json:"chain"`
	Receiver string    `json:"receiver"`
	Action   string    `json:"action"`
	Reason   string    `json:"reason"`
	Count    int       `json:"count"`
}

func maybeTime(n int64) *time.Time {
	if n == 0 {
		return nil
	}
	t := time.Unix(0, n).UTC()
	return &t
}

// Snapshot reads the current receiver status and most recent 100 events.
func (s *Store) Snapshot(ctx context.Context) (Status, error) {
	return s.snapshot(ctx, true)
}

func (s *Store) snapshot(ctx context.Context, history bool) (Status, error) {
	st := Status{Receivers: []ReceiverStatus{}, History: []Event{}}
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE pending=1),
    count(*) FILTER (WHERE requires_ack=1 AND acked=0 AND resolving=0 AND sent!=0)
    FROM occurrence WHERE resolved=0`).Scan(&st.PendingNotifications, &st.PendingAcknowledgements)
	if err != nil {
		return st, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT name,failures,reason,blocked,last_ok,next_try,delay FROM destination ORDER BY name")
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var r ReceiverStatus
		var last, next int64
		if err = rows.Scan(&r.Receiver, &r.ConsecutiveFailures, &r.Reason, &r.Blocked, &last, &next, &r.delay); err != nil {
			return st, err
		}
		r.LastSuccess, r.NextRetry = maybeTime(last), maybeTime(next)
		st.Receivers = append(st.Receivers, r)
	}
	if err = rows.Err(); err != nil || !history {
		return st, err
	}
	events, err := s.db.QueryContext(ctx, "SELECT at,chain,receiver,action,reason,count FROM history ORDER BY id DESC LIMIT 100")
	if err != nil {
		return st, err
	}
	defer events.Close()
	for events.Next() {
		var e Event
		var timestamp int64
		if err = events.Scan(&timestamp, &e.Chain, &e.Receiver, &e.Action, &e.Reason, &e.Count); err != nil {
			return st, err
		}
		e.Time = time.Unix(0, timestamp).UTC()
		st.History = append(st.History, e)
	}
	return st, events.Err()
}

// Preview counts currently actionable occurrences without modifying them.
func (s *Store) Preview(ctx context.Context, token string) (int, error) {
	if len(token) != 43 {
		return 0, nil
	}
	hash := sha256.Sum256([]byte(token))
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM occurrence WHERE resolved=0 AND resolving=0 AND acked=0 AND requires_ack=1 AND id IN (SELECT occurrence_id FROM confirmation WHERE digest=? AND created>=?)`, hash[:], s.now().Add(-7*24*time.Hour).UnixNano()).Scan(&n)
	return n, err
}
