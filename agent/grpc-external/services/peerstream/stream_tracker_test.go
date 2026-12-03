// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package peerstream

import (
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/sdk/testutil"
)

const (
	aPeerID = "63b60245-c475-426b-b314-4588d210859d"
)

func TestTracker_IsHealthy(t *testing.T) {
	type testcase struct {
		name         string
		tracker      *Tracker
		modifierFunc func(status *MutableStatus)
		expectedVal  bool
	}

	tcs := []testcase{
		{
			name:        "disconnect time within timeout",
			tracker:     NewTracker(defaultIncomingHeartbeatTimeout),
			expectedVal: true,
			modifierFunc: func(status *MutableStatus) {
				status.DisconnectTime = ptr(time.Now())
			},
		},
		{
			name:        "disconnect time past timeout",
			tracker:     NewTracker(1 * time.Millisecond),
			expectedVal: false,
			modifierFunc: func(status *MutableStatus) {
				status.DisconnectTime = ptr(time.Now().Add(-1 * time.Minute))
			},
		},
		{
			name:        "receive error before receive success within timeout",
			tracker:     NewTracker(defaultIncomingHeartbeatTimeout),
			expectedVal: true,
			modifierFunc: func(status *MutableStatus) {
				now := time.Now()
				status.LastRecvResourceSuccess = &now
				status.LastRecvError = ptr(now.Add(1 * time.Second))
			},
		},
		{
			name:        "receive error before receive success within timeout",
			tracker:     NewTracker(defaultIncomingHeartbeatTimeout),
			expectedVal: true,
			modifierFunc: func(status *MutableStatus) {
				now := time.Now()
				status.LastRecvResourceSuccess = &now
				status.LastRecvError = ptr(now.Add(1 * time.Second))
			},
		},
		{
			name:        "receive error before receive success past timeout",
			tracker:     NewTracker(1 * time.Millisecond),
			expectedVal: false,
			modifierFunc: func(status *MutableStatus) {
				now := time.Now().Add(-2 * time.Second)
				status.LastRecvResourceSuccess = &now
				status.LastRecvError = ptr(now.Add(1 * time.Second))
			},
		},
		{
			name:        "nack before ack within timeout",
			tracker:     NewTracker(defaultIncomingHeartbeatTimeout),
			expectedVal: true,
			modifierFunc: func(status *MutableStatus) {
				now := time.Now()
				status.LastAck = &now
				status.LastNack = ptr(now.Add(1 * time.Second))
			},
		},
		{
			name:        "nack before ack past timeout",
			tracker:     NewTracker(1 * time.Millisecond),
			expectedVal: false,
			modifierFunc: func(status *MutableStatus) {
				now := time.Now().Add(-2 * time.Second)
				status.LastAck = &now
				status.LastNack = ptr(now.Add(1 * time.Second))
			},
		},
		{
			name:        "healthy",
			tracker:     NewTracker(defaultIncomingHeartbeatTimeout),
			expectedVal: true,
		},
	}

	for _, tc := range tcs {
		t.Run(tc.name, func(t *testing.T) {
			tracker := tc.tracker

			st, err := tracker.Connected(aPeerID)
			require.NoError(t, err)
			require.True(t, st.Connected)

			if tc.modifierFunc != nil {
				tc.modifierFunc(st)
			}

			assert.Equal(t, tc.expectedVal, tracker.IsHealthy(st.GetStatus()))
		})
	}
}

func TestTracker_EnsureConnectedDisconnected(t *testing.T) {
	tracker := NewTracker(defaultIncomingHeartbeatTimeout)
	peerID := "63b60245-c475-426b-b314-4588d210859d"

	it := incrementalTime{
		base: time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC),
	}
	tracker.timeNow = it.Now

	var (
		statusPtr *MutableStatus
		err       error
	)

	testutil.RunStep(t, "new stream", func(t *testing.T) {
		statusPtr, err = tracker.Connected(peerID)
		require.NoError(t, err)

		expect := Status{
			Connected: true,
		}

		status, ok := tracker.StreamStatus(peerID)
		require.True(t, ok)
		require.Equal(t, expect, status)
	})

	testutil.RunStep(t, "duplicate gets rejected", func(t *testing.T) {
		_, err := tracker.Connected(peerID)
		require.Error(t, err)
		require.Contains(t, err.Error(), `there is an active stream for the given PeerID "63b60245-c475-426b-b314-4588d210859d"`)
	})

	var sequence uint64
	var lastSuccess *time.Time

	testutil.RunStep(t, "stream updated", func(t *testing.T) {
		statusPtr.TrackAck()
		sequence++

		status, ok := tracker.StreamStatus(peerID)
		require.True(t, ok)

		lastSuccess = ptr(it.base.Add(time.Duration(sequence) * time.Second).UTC())
		expect := Status{
			Connected: true,
			LastAck:   lastSuccess,
		}
		require.Equal(t, expect, status)
	})

	testutil.RunStep(t, "disconnect", func(t *testing.T) {
		tracker.DisconnectedGracefully(peerID)
		sequence++

		expect := Status{
			Connected:      false,
			DisconnectTime: ptr(it.base.Add(time.Duration(sequence) * time.Second).UTC()),
			LastAck:        lastSuccess,
		}
		status, ok := tracker.StreamStatus(peerID)
		require.True(t, ok)
		require.Equal(t, expect, status)
	})

	testutil.RunStep(t, "re-connect", func(t *testing.T) {
		_, err := tracker.Connected(peerID)
		require.NoError(t, err)

		// DisconnectTime is cleared on re-connect.
		expect := Status{
			Connected: true,
			LastAck:   lastSuccess,
		}

		status, ok := tracker.StreamStatus(peerID)
		require.True(t, ok)
		require.Equal(t, expect, status)
		require.True(t, tracker.IsHealthy(status))
	})

	testutil.RunStep(t, "delete", func(t *testing.T) {
		tracker.DeleteStatus(peerID)

		status, ok := tracker.StreamStatus(peerID)
		require.False(t, ok)
		require.Equal(t, Status{NeverConnected: true}, status)
	})
}

func TestTracker_connectedStreams(t *testing.T) {
	type testCase struct {
		name   string
		setup  func(t *testing.T, s *Tracker)
		expect []string
	}

	run := func(t *testing.T, tc testCase) {
		tracker := NewTracker(defaultIncomingHeartbeatTimeout)
		if tc.setup != nil {
			tc.setup(t, tracker)
		}

		streams := tracker.ConnectedStreams()

		var keys []string
		for key := range streams {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		require.Equal(t, tc.expect, keys)
	}

	tt := []testCase{
		{
			name:   "no streams",
			expect: nil,
		},
		{
			name: "all streams active",
			setup: func(t *testing.T, s *Tracker) {
				_, err := s.Connected("foo")
				require.NoError(t, err)

				_, err = s.Connected("bar")
				require.NoError(t, err)
			},
			expect: []string{"bar", "foo"},
		},
		{
			name: "mixed active and inactive",
			setup: func(t *testing.T, s *Tracker) {
				status, err := s.Connected("foo")
				require.NoError(t, err)

				// Mark foo as disconnected to avoid showing it as an active stream
				status.TrackDisconnectedGracefully()

				_, err = s.Connected("bar")
				require.NoError(t, err)
			},
			expect: []string{"bar"},
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			run(t, tc)
		})
	}
}

func TestMutableStatus_TrackConnected(t *testing.T) {
	s := MutableStatus{
		Status: Status{
			Connected:              false,
			NeverConnected:         true,
			DisconnectTime:         ptr(time.Now()),
			DisconnectErrorMessage: "disconnected",
		},
	}
	s.TrackConnected()

	require.True(t, s.IsConnected())
	require.True(t, s.Connected)
	require.False(t, s.NeverConnected)
	require.Nil(t, s.DisconnectTime)
	require.Empty(t, s.DisconnectErrorMessage)
}

func TestMutableStatus_TrackDisconnectedGracefully(t *testing.T) {
	it := incrementalTime{
		base: time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC),
	}
	disconnectTime := ptr(it.FutureNow(1))

	s := MutableStatus{
		timeNow: it.Now,
		Status: Status{
			Connected: true,
		},
	}

	s.TrackDisconnectedGracefully()

	require.False(t, s.IsConnected())
	require.False(t, s.Connected)
	require.Equal(t, disconnectTime, s.DisconnectTime)
	require.Empty(t, s.DisconnectErrorMessage)
}

func TestMutableStatus_TrackDisconnectedDueToError(t *testing.T) {
	it := incrementalTime{
		base: time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC),
	}
	disconnectTime := ptr(it.FutureNow(1))

	s := MutableStatus{
		timeNow: it.Now,
		Status: Status{
			Connected: true,
		},
	}

	s.TrackDisconnectedDueToError("disconnect err")

	require.False(t, s.IsConnected())
	require.False(t, s.Connected)
	require.Equal(t, disconnectTime, s.DisconnectTime)
	require.Equal(t, "disconnect err", s.DisconnectErrorMessage)
}

func TestTracker_DisconnectedIfCurrent(t *testing.T) {
	tracker := NewTracker(0)

	t.Run("current stream can disconnect", func(t *testing.T) {
		_, gen, err := tracker.ConnectedWithGeneration(aPeerID)
		require.NoError(t, err)

		tracker.DisconnectedDueToErrorIfCurrent(aPeerID, gen, "boom")
		status, ok := tracker.StreamStatus(aPeerID)
		require.True(t, ok)
		require.False(t, status.Connected)
		require.Equal(t, "boom", status.DisconnectErrorMessage)
	})

	t.Run("replaced stream can't disconnect its successor", func(t *testing.T) {
		_, oldGen, err := tracker.ConnectedWithGeneration(aPeerID)
		require.NoError(t, err)
		tracker.DisconnectedDueToErrorIfCurrent(aPeerID, oldGen, "old stream failed")

		_, newGen, err := tracker.ConnectedWithGeneration(aPeerID)
		require.NoError(t, err)
		require.NotEqual(t, oldGen, newGen)

		// The old stream's handler finishes unwinding after the new stream connected.
		tracker.DisconnectedDueToErrorIfCurrent(aPeerID, oldGen, "old stream failed again")
		tracker.DisconnectedGracefullyIfCurrent(aPeerID, oldGen)

		status, ok := tracker.StreamStatus(aPeerID)
		require.True(t, ok)
		require.True(t, status.Connected)
		require.Empty(t, status.DisconnectErrorMessage)

		tracker.DisconnectedGracefullyIfCurrent(aPeerID, newGen)
		status, _ = tracker.StreamStatus(aPeerID)
		require.False(t, status.Connected)
	})

	t.Run("generations stay unique after the status is deleted", func(t *testing.T) {
		_, oldGen, err := tracker.ConnectedWithGeneration(aPeerID)
		require.NoError(t, err)
		tracker.DeleteStatus(aPeerID)

		_, newGen, err := tracker.ConnectedWithGeneration(aPeerID)
		require.NoError(t, err)
		require.NotEqual(t, oldGen, newGen)

		tracker.DisconnectedDueToErrorIfCurrent(aPeerID, oldGen, "stale")
		status, _ := tracker.StreamStatus(aPeerID)
		require.True(t, status.Connected)
	})

	t.Run("a rejected duplicate gets no generation", func(t *testing.T) {
		tracker := NewTracker(0)
		_, _, err := tracker.ConnectedWithGeneration(aPeerID)
		require.NoError(t, err)
		_, _, err = tracker.ConnectedWithGeneration(aPeerID)
		require.ErrorContains(t, err, "there is an active stream")
		status, _ := tracker.StreamStatus(aPeerID)
		require.True(t, status.Connected)
	})
}

// manualClock is a test clock that only moves when advanced.
type manualClock struct{ now time.Time }

func (c *manualClock) Now() time.Time          { return c.now }
func (c *manualClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

// TestTracker_IsHealthy_ConnectionLifecycle drives the tracker through the calls the server makes for an accepting
// stream (Connected), a dialing stream (Register, then Connected) and reconnects on the same leader. It checks
// the value emitPeeringMetricsOnce would report for consul.peering.healthy.
func TestTracker_IsHealthy_ConnectionLifecycle(t *testing.T) {
	const timeout = 2 * time.Minute

	newTracker := func() (*Tracker, *manualClock) {
		clock := &manualClock{now: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)}
		tracker := NewTracker(timeout)
		// Set the clock before any status is created: each status copies the tracker's clock.
		tracker.setClock(clock.Now)
		return tracker, clock
	}

	// healthy mirrors the health calculation in emitPeeringMetricsOnce (agent/consul/leader_peering.go).
	healthy := func(t *testing.T, tracker *Tracker) bool {
		t.Helper()
		status, ok := tracker.StreamStatus(aPeerID)
		require.True(t, ok)
		return !status.NeverConnected && tracker.IsHealthy(status)
	}

	t.Run("dialer: registered but never connected", func(t *testing.T) {
		tracker, _ := newTracker()
		_, err := tracker.Register(aPeerID)
		require.NoError(t, err)
		require.False(t, healthy(t, tracker))
	})

	for _, tc := range []struct {
		name     string
		register bool
	}{
		{name: "acceptor", register: false},
		{name: "dialer", register: true},
	} {
		t.Run(tc.name+": connect and reconnect on the same tracker", func(t *testing.T) {
			tracker, clock := newTracker()
			if tc.register {
				_, err := tracker.Register(aPeerID)
				require.NoError(t, err)
			}

			for attempt := 0; attempt < 3; attempt++ {
				_, err := tracker.Connected(aPeerID)
				require.NoError(t, err)
				require.True(t, healthy(t, tracker), "just connected, attempt %d", attempt)

				clock.Advance(10 * time.Minute)
				require.True(t, healthy(t, tracker), "still connected, attempt %d", attempt)

				tracker.DisconnectedDueToError(aPeerID, "stream ended unexpectedly")
				clock.Advance(timeout - time.Second)
				require.True(t, healthy(t, tracker), "disconnected within the heartbeat timeout, attempt %d", attempt)

				clock.Advance(2 * time.Second)
				require.False(t, healthy(t, tracker), "disconnected past the heartbeat timeout, attempt %d", attempt)
			}
		})
	}
}
