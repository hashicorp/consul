// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-metrics"
)

// maxLoggedMissing caps how many missing items the gate names in a log line. A
// transparent proxy can have thousands of upstreams.
const maxLoggedMissing = 10

// gatedSnapshot is the slice of *proxycfg.ConfigSnapshot that bootstrapGate
// needs: the completeness check for each proxy kind that has one. Each returns
// nil for every other kind.
type gatedSnapshot interface {
	APIGatewayDiscoveryChainsMissingEndpoints() []string
	ConnectProxyUpstreamsMissing() []string
}

// gatePolicy is how the gate treats one proxy kind.
type gatePolicy struct {
	kind string

	// timeout bounds the hold. A negative timeout disables the gate for this
	// kind.
	timeout time.Duration

	// holdResumed keeps holding a stream on which Envoy advertised
	// initial_resource_versions.
	holdResumed bool

	holdMsg    string
	releaseMsg string
}

func (p *gatePolicy) labels() []metrics.Label {
	return []metrics.Label{{Name: "kind", Value: p.kind}}
}

// bootstrapGate holds an xDS stream's FIRST push until the snapshot behind it
// is complete enough to be safe to send.
//
//   - api-gateway: every synthesized discovery chain that will be
//     rendered into CDS must also have its EDS endpoints, so a cold-starting
//     Envoy never initializes over clusters without endpoint assignments.
//   - connect-proxy: every upstream must have its discovery chain
//     and endpoints. Otherwise the push omits upstream clusters and, for a
//     transparent proxy with MeshDestinationsOnly, the whole outbound listener.
//     On a resumed stream delta xDS then REMOVES those resources from Envoy, so
//     unlike api-gateway, resumed connect-proxy streams are held too. A resumed
//     Envoy keeps serving its last config while the push is held.
//
// Three properties keep the gate from becoming a liveness hazard, which matters
// because Consul programs lds_config/cds_config with initial_fetch_timeout: 0s,
// meaning a withheld push leaves a cold Envoy waiting indefinitely:
//
//  1. It is first-push only. Once a push is allowed the gate stays open for the
//     life of the stream, so steady-state updates are never withheld and a
//     later, transiently-incomplete snapshot cannot re-close it.
//  2. It is bounded per kind. If the check is never satisfied the gate opens
//     anyway and pushes what it has.
//  3. It can be disabled per kind with a negative timeout (see
//     EnvBootstrapGateTimeout and EnvConnectProxyBootstrapGateTimeout).
//
// The zero value is not usable; construct with newBootstrapGate.
type bootstrapGate struct {
	apiGateway   gatePolicy
	connectProxy gatePolicy

	open    bool
	resumed bool
	expired bool

	held    *gatePolicy
	timer   *time.Timer
	started time.Time
}

// newBootstrapGate returns a gate with the given per-kind timeouts. A zero
// timeout means that kind's default; a negative timeout disables the gate for
// that kind.
func newBootstrapGate(apiGatewayTimeout, connectProxyTimeout time.Duration) *bootstrapGate {
	if apiGatewayTimeout == 0 {
		apiGatewayTimeout = DefaultBootstrapGateTimeout
	}
	if connectProxyTimeout == 0 {
		connectProxyTimeout = DefaultConnectProxyBootstrapGateTimeout
	}
	return &bootstrapGate{
		apiGateway: gatePolicy{
			kind:    "api-gateway",
			timeout: apiGatewayTimeout,
			// A resumed api-gateway Envoy is past worker startup, which is the
			// only thing this gate protects.
			holdResumed: false,
			holdMsg:     "api-gateway: holding initial xDS push until discovery-chain endpoints are assembled",
			releaseMsg: "api-gateway: releasing initial xDS push before discovery-chain endpoints were assembled; " +
				"the gateway may answer 503 for these targets until their endpoints arrive",
		},
		connectProxy: gatePolicy{
			kind:        "connect-proxy",
			timeout:     connectProxyTimeout,
			holdResumed: true,
			holdMsg:     "connect-proxy: holding initial xDS push until upstream configuration is loaded",
			releaseMsg: "connect-proxy: releasing initial xDS push before upstream configuration was loaded; " +
				"Envoy may lose listeners or clusters for these upstreams until they arrive",
		},
	}
}

// expiryCh returns the channel that fires when the gate has held a push for
// longer than its timeout. It is nil — and therefore blocks forever, which is
// what a select wants — until the gate actually starts holding something.
func (g *bootstrapGate) expiryCh() <-chan time.Time {
	if g.timer == nil {
		return nil
	}
	return g.timer.C
}

// markExpired records that expiryCh fired. The next allow call will open the
// gate regardless of snapshot completeness.
func (g *bootstrapGate) markExpired() {
	g.expired = true
}

// markResumedStream records that Envoy advertised resources it already holds.
func (g *bootstrapGate) markResumedStream() {
	g.resumed = true
}

// stop releases the gate's timer. Safe to call on an unused or already-open gate.
func (g *bootstrapGate) stop() {
	if g.timer != nil {
		g.timer.Stop()
		g.timer = nil
	}
}

// pending returns the policy that applies to an incomplete snapshot and what it
// is missing, or nil if the snapshot is complete.
func (g *bootstrapGate) pending(snapshot gatedSnapshot) (*gatePolicy, []string) {
	if missing := snapshot.APIGatewayDiscoveryChainsMissingEndpoints(); len(missing) > 0 {
		return &g.apiGateway, missing
	}
	if missing := snapshot.ConnectProxyUpstreamsMissing(); len(missing) > 0 {
		return &g.connectProxy, missing
	}
	return nil, nil
}

// allow reports whether the stream may push this snapshot. It returns false
// only while the stream's first push would be built from an incomplete
// snapshot, and only until that kind's timeout elapses.
func (g *bootstrapGate) allow(logger hclog.Logger, snapshot gatedSnapshot) bool {
	if g.open {
		return true
	}

	policy, missing := g.pending(snapshot)

	switch {
	case policy == nil || policy.timeout < 0 || (g.resumed && !policy.holdResumed):
		if g.held != nil {
			metrics.MeasureSinceWithLabels([]string{"xds", "server", "bootstrapGateHeld"}, g.started, g.held.labels())
		}

	case g.expired:
		logger.Warn(policy.releaseMsg,
			"held", time.Since(g.started), "missing_count", len(missing), "missing", truncateMissing(missing))
		metrics.IncrCounterWithLabels([]string{"xds", "server", "bootstrapGateTimeout"}, 1, policy.labels())

	default:
		if g.timer == nil {
			g.held = policy
			g.started = time.Now()
			g.timer = time.NewTimer(policy.timeout)
		}
		logger.Debug(policy.holdMsg,
			"resumed_stream", g.resumed, "missing_count", len(missing), "missing", truncateMissing(missing))
		return false
	}

	g.stop()
	g.open = true
	return true
}

func truncateMissing(missing []string) []string {
	if len(missing) > maxLoggedMissing {
		return missing[:maxLoggedMissing]
	}
	return missing
}
