// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/sdk/testutil"
)

// fakeSnapshot stands in for *proxycfg.ConfigSnapshot so these tests can drive
// the gate through states that are awkward to assemble from a real snapshot.
type fakeSnapshot struct {
	apiGatewayMissing   []string
	connectProxyMissing []string
}

func (f fakeSnapshot) APIGatewayDiscoveryChainsMissingEndpoints() []string {
	return f.apiGatewayMissing
}
func (f fakeSnapshot) ConnectProxyUpstreamsMissing() []string { return f.connectProxyMissing }

var (
	incompleteSnapshot             = fakeSnapshot{apiGatewayMissing: []string{"web/web.default.default.dc1"}}
	completeSnapshot               = fakeSnapshot{}
	incompleteConnectProxySnapshot = fakeSnapshot{connectProxyMissing: []string{"discovery-chain:web"}}
)

func TestBootstrapGate(t *testing.T) {
	logger := testutil.Logger(t)

	t.Run("complete snapshot is pushed immediately", func(t *testing.T) {
		g := newBootstrapGate(0, 0)
		require.True(t, g.allow(logger, completeSnapshot))
		require.Nil(t, g.expiryCh(), "a gate that never held should not arm its timer")
	})

	t.Run("incomplete snapshot is held until endpoints arrive", func(t *testing.T) {
		g := newBootstrapGate(time.Minute, 0)

		require.False(t, g.allow(logger, incompleteSnapshot))
		require.NotNil(t, g.expiryCh(), "holding a push must arm the deadline")

		require.True(t, g.allow(logger, completeSnapshot))
		require.Nil(t, g.expiryCh(), "the deadline must be released once the gate opens")
	})

	t.Run("gate stays open once a push is allowed", func(t *testing.T) {
		g := newBootstrapGate(time.Minute, 0)
		require.True(t, g.allow(logger, completeSnapshot))

		// Steady-state churn can legitimately produce a transiently incomplete
		// snapshot. That must never re-close the gate and withhold updates from
		// an Envoy that is already serving traffic.
		require.True(t, g.allow(logger, incompleteSnapshot))
	})

	t.Run("resumed stream is never held", func(t *testing.T) {
		g := newBootstrapGate(time.Minute, 0)
		g.markResumedStream()

		// Envoy already finished initialization, so there is nothing to protect
		// and delaying its config would only slow reconvergence.
		require.True(t, g.allow(logger, incompleteSnapshot))
	})

	t.Run("resumed stream detected while already holding", func(t *testing.T) {
		g := newBootstrapGate(time.Minute, 0)
		require.False(t, g.allow(logger, incompleteSnapshot))

		g.markResumedStream()
		require.True(t, g.allow(logger, incompleteSnapshot))
		require.Nil(t, g.expiryCh())
	})

	t.Run("expiry releases the push rather than wedging the stream", func(t *testing.T) {
		g := newBootstrapGate(time.Millisecond, 0)

		require.False(t, g.allow(logger, incompleteSnapshot))

		select {
		case <-g.expiryCh():
		case <-time.After(time.Second):
			t.Fatal("gate deadline never fired")
		}
		g.markExpired()

		require.True(t, g.allow(logger, incompleteSnapshot),
			"an expired gate must push what it has; Envoy is configured to wait forever otherwise")
	})

	t.Run("negative timeout disables the gate", func(t *testing.T) {
		g := newBootstrapGate(-1, 0)
		require.True(t, g.allow(logger, incompleteSnapshot))
		require.Nil(t, g.expiryCh())
	})

	t.Run("stop is safe on an unused gate", func(t *testing.T) {
		newBootstrapGate(time.Minute, 0).stop()
	})
}

// TestBootstrapGate_UngatedKinds asserts the gate is inert for proxy kinds that
// have no completeness check, so they keep their existing first-push behaviour.
// A connect proxy with no upstreams has nothing to wait for either.
func TestBootstrapGate_UngatedKinds(t *testing.T) {
	logger := testutil.Logger(t)

	for _, kind := range []structs.ServiceKind{
		structs.ServiceKindConnectProxy,
		structs.ServiceKindMeshGateway,
		structs.ServiceKindTerminatingGateway,
		structs.ServiceKindIngressGateway,
	} {
		t.Run(string(kind), func(t *testing.T) {
			snap := &proxycfg.ConfigSnapshot{Kind: kind}
			require.True(t, newBootstrapGate(time.Minute, time.Minute).allow(logger, snap))
		})
	}
}

// TestBootstrapGate_ConnectProxy covers the connect-proxy policy. Unlike the api-gateway gate,
// the connect-proxy gate also holds resumed streams: a resumed Envoy keeps
// serving its last config while the push is held, whereas pushing a snapshot
// without upstream data makes delta xDS remove that config.
func TestBootstrapGate_ConnectProxy(t *testing.T) {
	logger := testutil.Logger(t)

	t.Run("incomplete snapshot is held until upstream data arrives", func(t *testing.T) {
		g := newBootstrapGate(0, time.Minute)
		require.False(t, g.allow(logger, incompleteConnectProxySnapshot))
		require.NotNil(t, g.expiryCh())

		require.True(t, g.allow(logger, completeSnapshot))
		require.Nil(t, g.expiryCh())
	})

	t.Run("resumed stream is held too", func(t *testing.T) {
		g := newBootstrapGate(0, time.Minute)
		g.markResumedStream()
		require.False(t, g.allow(logger, incompleteConnectProxySnapshot))

		g.markResumedStream()
		require.False(t, g.allow(logger, incompleteConnectProxySnapshot),
			"a resume detected while holding must not release the push")

		require.True(t, g.allow(logger, completeSnapshot))
	})

	t.Run("gate stays open once a push is allowed", func(t *testing.T) {
		g := newBootstrapGate(0, time.Minute)
		require.True(t, g.allow(logger, completeSnapshot))
		require.True(t, g.allow(logger, incompleteConnectProxySnapshot),
			"steady-state updates must never be withheld")
	})

	t.Run("expiry releases the push", func(t *testing.T) {
		g := newBootstrapGate(0, time.Millisecond)
		g.markResumedStream()
		require.False(t, g.allow(logger, incompleteConnectProxySnapshot))

		select {
		case <-g.expiryCh():
		case <-time.After(time.Second):
			t.Fatal("gate deadline never fired")
		}
		g.markExpired()
		require.True(t, g.allow(logger, incompleteConnectProxySnapshot))
	})

	t.Run("each kind is disabled independently", func(t *testing.T) {
		connectProxyDisabled := newBootstrapGate(time.Minute, -1)
		require.True(t, connectProxyDisabled.allow(logger, incompleteConnectProxySnapshot))
		require.Nil(t, connectProxyDisabled.expiryCh())
		require.False(t, newBootstrapGate(time.Minute, -1).allow(logger, incompleteSnapshot),
			"disabling the connect-proxy gate must not disable the api-gateway gate")

		require.False(t, newBootstrapGate(-1, time.Minute).allow(logger, incompleteConnectProxySnapshot),
			"disabling the api-gateway gate must not disable the connect-proxy gate")
	})

	t.Run("zero timeout uses the connect-proxy default", func(t *testing.T) {
		g := newBootstrapGate(0, 0)
		require.Equal(t, DefaultConnectProxyBootstrapGateTimeout, g.connectProxy.timeout)
	})
}
