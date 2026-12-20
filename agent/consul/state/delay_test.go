// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package state

import (
	"testing"
	"time"
)

func TestDelay(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	d := NewDelay()

	// An unknown key should have a time in the past.
	if exp := d.GetExpiration("nope", nil); !exp.Before(time.Now()) {
		t.Fatalf("bad: %v", exp)
	}

	// Add a key and set a short expiration.
	now := time.Now()
	delay := 250 * time.Millisecond
	d.SetExpiration("bye", now, delay, nil)
	if exp := d.GetExpiration("bye", nil); !exp.After(now) {
		t.Fatalf("bad: %v", exp)
	}

	// Wait for the key to expire and check again.
	time.Sleep(2 * delay)
	if exp := d.GetExpiration("bye", nil); !exp.Before(now) {
		t.Fatalf("bad: %v", exp)
	}
}

func TestDelay_EarlierTimerDoesNotCancelLaterDelay(t *testing.T) {
	d := NewDelay()

	now := time.Now()
	d.SetExpiration("k", now, 50*time.Millisecond, nil)
	later := now.Add(2 * time.Second)
	d.SetExpiration("k", now, 2*time.Second, nil)

	// Wait for the first timer to fire.
	time.Sleep(200 * time.Millisecond)
	if exp := d.GetExpiration("k", nil); !exp.Equal(later) {
		t.Fatalf("later delay was cancelled by earlier timer: got %v, want %v", exp, later)
	}
}
