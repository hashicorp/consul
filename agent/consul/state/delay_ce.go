// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !consulent

package state

import (
	"sync"
	"time"

	"github.com/hashicorp/consul/acl"
)

// Delay is used to mark certain locks as unacquirable. When a lock is
// forcefully released (failing health check, destroyed session, etc.), it is
// subject to the LockDelay imposed by the session. This prevents another
// session from acquiring the lock for some period of time as a protection
// against split-brains. This is inspired by the lock-delay in Chubby. Because
// this relies on wall-time, we cannot assume all peers perceive time as flowing
// uniformly. This means KVSLock MUST ignore lockDelay, since the lockDelay may
// have expired on the leader, but not on the follower. Rejecting the lock could
// result in inconsistencies in the FSMs due to the rate time progresses. Instead,
// only the opinion of the leader is respected, and the Raft log is never
// questioned.
type Delay struct {
	// delay has the set of active delay expiration times, organized by key.
	delay map[string]time.Time

	// timers holds the pending expiry timer for each key in delay.
	timers map[string]*time.Timer

	// lock protects the delay map.
	lock sync.RWMutex
}

// NewDelay returns a new delay manager.
func NewDelay() *Delay {
	return &Delay{
		delay:  make(map[string]time.Time),
		timers: make(map[string]*time.Timer),
	}
}

// GetExpiration returns the expiration time of a key lock delay. This must be
// checked on the leader node, and not in KVSLock due to the variability of
// clocks.
func (d *Delay) GetExpiration(key string, entMeta *acl.EnterpriseMeta) time.Time {
	d.lock.RLock()
	expires := d.delay[key]
	d.lock.RUnlock()
	return expires
}

// SetExpiration sets the expiration time for the lock delay to the given
// delay from the given now time.
func (d *Delay) SetExpiration(key string, now time.Time, delay time.Duration, entMeta *acl.EnterpriseMeta) {
	d.lock.Lock()
	defer d.lock.Unlock()

	// Replace any pending timer so an earlier delay cannot remove this one.
	if prev, ok := d.timers[key]; ok {
		prev.Stop()
	}

	d.delay[key] = now.Add(delay)
	var t *time.Timer
	t = time.AfterFunc(delay, func() {
		d.lock.Lock()
		defer d.lock.Unlock()
		// An already-fired earlier timer may be waiting on the lock; only the
		// timer that is still current for the key may remove the entry.
		if d.timers[key] == t {
			delete(d.delay, key)
			delete(d.timers, key)
		}
	})
	d.timers[key] = t
}
