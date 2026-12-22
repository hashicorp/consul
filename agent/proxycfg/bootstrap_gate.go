// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package proxycfg

import (
	"sort"

	"github.com/hashicorp/consul/agent/structs"
)

// ConnectProxyUpstreamsMissing returns the upstream data a connect proxy's
// snapshot still lacks, named by the watch that will supply it. It returns nil
// for other kinds, and for a connect proxy whose upstream data has arrived.
//
// Valid() deliberately does not wait for upstream data so that steady-state
// updates are never withheld, but a stream's first push built from such a
// snapshot is harmful. It omits upstream clusters and, for a transparent proxy
// with MeshDestinationsOnly, the whole outbound listener. On a resumed stream,
// delta xDS then removes those resources from Envoy. The xDS
// bootstrap gate holds the first push until this is empty.
//
// Only data that decides which listeners, filter chains and clusters exist is
// checked, because only those (wildcard) resource types are ever removed from
// Envoy. Endpoints of failover, remote-datacenter or mesh-gateway targets only
// change EDS content, which delta xDS never removes from a resumed Envoy, and
// their watches are forwarded to other datacenters, so they can fail for as
// long as a remote datacenter is unreachable.
func (s *ConfigSnapshot) ConnectProxyUpstreamsMissing() []string {
	if s.Kind != structs.ServiceKindConnectProxy {
		return nil
	}
	return s.ConnectProxy.upstreamsMissing(s.Proxy.Mode == structs.ProxyModeTransparent)
}

func (c *configSnapshotConnectProxy) upstreamsMissing(transparent bool) []string {
	var missing []string

	if transparent {
		if !c.IntentionUpstreamsSet {
			missing = append(missing, intentionUpstreamsID)
		}
		if !c.PeeredUpstreamsSet {
			missing = append(missing, peeredUpstreamsID)
		}
	}

	// Every upstream rendered from a discovery chain needs its chain: the
	// chain decides its clusters and its listener or filter chain. These are
	// the upstreams inferred from intentions, plus explicit upstreams with a
	// local bind port or socket (mirrors GetUpstream). Peered upstreams have no
	// chain and are covered below.
	for uid := range c.IntentionUpstreams {
		chain := c.DiscoveryChain[uid]
		if chain == nil {
			missing = append(missing, "discovery-chain:"+uid.String())
			continue
		}
		// A transparent proxy matches an upstream's virtual IPs, including the
		// Kubernetes ClusterIP carried on its endpoints, using the endpoints of
		// the chain's own service. That watch is always local to this
		// datacenter.
		if _, ok := c.WatchedUpstreamEndpoints[uid][chain.ID()]; transparent && !ok {
			missing = append(missing, uid.String()+"/"+chain.ID())
		}
	}
	for uid, u := range c.UpstreamConfig {
		if u == nil || u.DestinationName == structs.WildcardSpecifier || u.CentrallyConfigured ||
			u.DestinationPeer != "" || u.DestinationType == structs.UpstreamDestTypePreparedQuery ||
			!u.HasLocalPortOrSocket() {
			continue
		}
		if _, implicit := c.IntentionUpstreams[uid]; implicit {
			continue
		}
		if c.DiscoveryChain[uid] == nil {
			missing = append(missing, "discovery-chain:"+uid.String())
		}
	}

	// Peered upstreams, and peered targets of discovery chains, are rendered
	// only once both their endpoints and their peer's trust bundle are known
	// (see PeeredUpstreamIDs). Both come from data replicated to this
	// datacenter.
	c.PeerUpstreamEndpoints.ForEachKey(func(uid UpstreamID) bool {
		if !c.PeerUpstreamEndpoints.IsReceived(uid) {
			missing = append(missing, upstreamPeerWatchIDPrefix+uid.String())
		}
		return true
	})
	c.UpstreamPeerTrustBundles.ForEachKey(func(peer PeerName) bool {
		if !c.UpstreamPeerTrustBundles.IsReceived(peer) {
			missing = append(missing, peerTrustBundleIDPrefix+peer)
		}
		return true
	})

	if len(missing) == 0 {
		return nil
	}
	sort.Strings(missing)
	return missing
}
