// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// lockFakeConsul is a small in-memory Consul HTTP API for the Lock and
// RenewPeriodic tests. It implements the session and KV endpoints they use,
// so the tests do not need a consul binary.
type lockFakeConsul struct {
	mu        sync.Mutex
	index     uint64
	notify    chan struct{}
	closed    chan struct{}
	closeOnce sync.Once

	sessions    map[string]*lockFakeSession
	nextSession int
	kv          map[string]*KVPair

	failRenewUntil time.Time
	renewAttempts  int
	renewSuccesses int
}

type lockFakeSession struct {
	ID       string
	Name     string
	TTL      string
	Behavior string
}

func newLockFakeConsul(t *testing.T) (*lockFakeConsul, *Client) {
	t.Helper()
	f := &lockFakeConsul{
		notify:   make(chan struct{}),
		closed:   make(chan struct{}),
		sessions: make(map[string]*lockFakeSession),
		kv:       make(map[string]*KVPair),
	}
	ts := httptest.NewServer(f)
	t.Cleanup(func() {
		f.closeOnce.Do(func() { close(f.closed) })
		ts.Close()
	})

	cfg := DefaultConfig()
	cfg.Address = ts.URL
	c, err := NewClient(cfg)
	require.NoError(t, err)
	return f, c
}

func (f *lockFakeConsul) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodPut && r.URL.Path == "/v1/session/create":
		f.handleSessionCreate(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/session/destroy/"):
		f.handleSessionDestroy(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/session/renew/"):
		f.handleSessionRenew(w, r)
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/kv/"):
		f.handleKVGet(w, r)
	case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/kv/"):
		f.handleKVPut(w, r)
	default:
		http.Error(w, "unexpected request "+r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

func (f *lockFakeConsul) bumpLocked() {
	f.index++
	close(f.notify)
	f.notify = make(chan struct{})
}

func (f *lockFakeConsul) cloneKVPairLocked(p *KVPair) *KVPair {
	if p == nil {
		return nil
	}
	clone := *p
	clone.Value = append([]byte(nil), p.Value...)
	return &clone
}

func (f *lockFakeConsul) handleSessionCreate(w http.ResponseWriter, r *http.Request) {
	var body map[string]interface{}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && err != io.EOF {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextSession++
	id := fmt.Sprintf("session-%d", f.nextSession)
	sess := &lockFakeSession{ID: id}
	if v, ok := body["Name"].(string); ok {
		sess.Name = v
	}
	if v, ok := body["TTL"].(string); ok {
		sess.TTL = v
	}
	if v, ok := body["Behavior"].(string); ok {
		sess.Behavior = v
	}
	f.sessions[id] = sess
	_ = json.NewEncoder(w).Encode(map[string]string{"ID": id})
}

func (f *lockFakeConsul) handleSessionDestroy(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/v1/session/destroy/")
	f.mu.Lock()
	defer f.mu.Unlock()
	sess := f.sessions[id]
	delete(f.sessions, id)
	changed := false
	for key, pair := range f.kv {
		if pair.Session != id {
			continue
		}
		if sess != nil && sess.Behavior == SessionBehaviorDelete {
			delete(f.kv, key)
		} else {
			clone := f.cloneKVPairLocked(pair)
			clone.Session = ""
			f.kv[key] = clone
		}
		changed = true
	}
	if changed {
		f.bumpLocked()
	}
	_, _ = w.Write([]byte("true"))
}

func (f *lockFakeConsul) handleSessionRenew(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimPrefix(r.URL.Path, "/v1/session/renew/")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewAttempts++
	sess := f.sessions[id]
	if sess == nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if !f.failRenewUntil.IsZero() && time.Now().Before(f.failRenewUntil) {
		http.Error(w, "renewal unavailable", http.StatusInternalServerError)
		return
	}
	f.renewSuccesses++
	_ = json.NewEncoder(w).Encode([]*SessionEntry{{
		ID:       sess.ID,
		Name:     sess.Name,
		TTL:      sess.TTL,
		Behavior: sess.Behavior,
	}})
}

func (f *lockFakeConsul) handleKVGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if idxStr := q.Get("index"); idxStr != "" {
		if idx, err := strconv.ParseUint(idxStr, 10, 64); err == nil && idx > 0 {
			wait, err := time.ParseDuration(q.Get("wait"))
			if err != nil || wait <= 0 {
				wait = 250 * time.Millisecond
			}
			f.waitForIndex(r.Context(), idx, wait)
		}
	}

	key := strings.TrimPrefix(r.URL.Path, "/v1/kv/")
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("X-Consul-Index", strconv.FormatUint(f.index, 10))
	w.Header().Set("X-Consul-KnownLeader", "true")
	w.Header().Set("X-Consul-LastContact", "0")

	pair, ok := f.kv[key]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode([]*KVPair{f.cloneKVPairLocked(pair)})
}

func (f *lockFakeConsul) waitForIndex(ctx context.Context, idx uint64, wait time.Duration) {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		f.mu.Lock()
		if f.index > idx {
			f.mu.Unlock()
			return
		}
		ch := f.notify
		f.mu.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			return
		case <-ctx.Done():
			return
		case <-f.closed:
			return
		}
	}
}

func (f *lockFakeConsul) handleKVPut(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/v1/kv/")
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	var flags uint64
	if v := q.Get("flags"); v != "" {
		if parsed, err := strconv.ParseUint(v, 10, 64); err == nil {
			flags = parsed
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case q.Has("acquire"):
		sess := q.Get("acquire")
		if _, ok := f.sessions[sess]; !ok {
			http.Error(w, "invalid session", http.StatusInternalServerError)
			return
		}
		if existing, ok := f.kv[key]; ok && existing.Session != "" && existing.Session != sess {
			_, _ = w.Write([]byte("false"))
			return
		}
		f.bumpLocked()
		existing, ok := f.kv[key]
		pair := &KVPair{
			Key:         key,
			Value:       append([]byte(nil), body...),
			Flags:       flags,
			Session:     sess,
			ModifyIndex: f.index,
		}
		if ok {
			pair.CreateIndex = existing.CreateIndex
			pair.LockIndex = existing.LockIndex
		} else {
			pair.CreateIndex = f.index
		}
		f.kv[key] = pair
		_, _ = w.Write([]byte("true"))

	case q.Has("release"):
		sess := q.Get("release")
		existing, ok := f.kv[key]
		if !ok || existing.Session != sess {
			_, _ = w.Write([]byte("false"))
			return
		}
		clone := f.cloneKVPairLocked(existing)
		clone.Value = append([]byte(nil), body...)
		clone.Flags = flags
		clone.Session = ""
		f.bumpLocked()
		clone.ModifyIndex = f.index
		f.kv[key] = clone
		_, _ = w.Write([]byte("true"))

	default:
		http.Error(w, "unsupported KV operation", http.StatusBadRequest)
	}
}

func (f *lockFakeConsul) sessionIDByName(name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, sess := range f.sessions {
		if sess.Name == name {
			return id
		}
	}
	return ""
}

func (f *lockFakeConsul) renewCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.renewAttempts
}

func (f *lockFakeConsul) renewSuccessCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.renewSuccesses
}

func (f *lockFakeConsul) failRenewsUntil(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failRenewUntil = t
}

func TestAPI_LockSessionOptsNoTTLDestroysSession(t *testing.T) {
	f, c := newLockFakeConsul(t)

	lock, err := c.LockOpts(&LockOptions{
		Key:         "test/lock/no-ttl",
		SessionOpts: &SessionEntry{Name: "no-ttl", Behavior: SessionBehaviorDelete},
		SessionTTL:  "60ms", // ignored when SessionOpts is given
	})
	require.NoError(t, err)

	_, err = lock.Lock(nil)
	require.NoError(t, err)

	// Hold the lock longer than half of the ignored SessionTTL. The session
	// has no TTL, so it must not be renewed or expire.
	time.Sleep(150 * time.Millisecond)
	require.Zero(t, f.renewCount(), "session without a TTL should not be renewed")

	require.NoError(t, lock.Unlock())
	require.Eventually(t, func() bool {
		return f.sessionIDByName("no-ttl") == ""
	}, time.Second, 10*time.Millisecond, "session was not destroyed on Unlock")
}

func TestAPI_LockSessionOptsTTLUsedForRenewal(t *testing.T) {
	f, c := newLockFakeConsul(t)

	lock, err := c.LockOpts(&LockOptions{
		Key:         "test/lock/session-ttl",
		SessionOpts: &SessionEntry{Name: "with-ttl", TTL: "3s", Behavior: SessionBehaviorDelete},
		SessionTTL:  "120ms", // ignored when SessionOpts is given
	})
	require.NoError(t, err)

	// Fail renewals for longer than the ignored SessionTTL, but less than
	// the SessionOpts TTL.
	f.failRenewsUntil(time.Now().Add(1600 * time.Millisecond))

	_, err = lock.Lock(nil)
	require.NoError(t, err)

	// With the SessionOpts TTL (3s) the renewal loop keeps trying and
	// succeeds after the outage. With the ignored SessionTTL (120ms) it
	// would have given up after about a second.
	require.Eventually(t, func() bool {
		return f.renewSuccessCount() > 0
	}, 4*time.Second, 20*time.Millisecond, "session was not renewed after the outage")

	require.NoError(t, lock.Unlock())
	require.Eventually(t, func() bool {
		return f.sessionIDByName("with-ttl") == ""
	}, time.Second, 10*time.Millisecond, "session was not destroyed on Unlock")
}

func TestAPI_SessionRenewPeriodicNoTTLReply(t *testing.T) {
	f, c := newLockFakeConsul(t)
	session := c.Session()

	id, _, err := session.Create(&SessionEntry{Name: "no-ttl", Behavior: SessionBehaviorDelete}, nil)
	require.NoError(t, err)

	doneCh := make(chan struct{})
	errCh := make(chan error, 1)
	go func() {
		errCh <- session.RenewPeriodic("100ms", id, nil, doneCh)
	}()

	// A renew reply for a session without a TTL has an empty TTL. The loop
	// must keep running so it can still destroy the session on doneCh.
	deadline := time.After(2 * time.Second)
	for f.renewCount() < 3 {
		select {
		case err := <-errCh:
			t.Fatalf("RenewPeriodic returned early after %d renewals: %v", f.renewCount(), err)
		case <-time.After(10 * time.Millisecond):
		case <-deadline:
			t.Fatalf("RenewPeriodic stopped renewing after %d renewals", f.renewCount())
		}
	}

	select {
	case err := <-errCh:
		t.Fatalf("RenewPeriodic returned early: %v", err)
	default:
	}

	close(doneCh)
	select {
	case err := <-errCh:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("RenewPeriodic did not stop")
	}

	require.Eventually(t, func() bool {
		return f.sessionIDByName("no-ttl") == ""
	}, time.Second, 10*time.Millisecond, "session was not destroyed")
}
