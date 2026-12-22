// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package proxycfg

import (
	"fmt"
	"testing"

	testinginterface "github.com/mitchellh/go-testing-interface"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/configentry"
	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/consul/discoverychain"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/proto/private/pbpeering"
)

func tproxyNodeServiceNoUpstreams(ns *structs.NodeService) {
	ns.Proxy.Mode = structs.ProxyModeTransparent
	ns.Proxy.Upstreams = nil
}

// tproxyBaseEvents removes the explicit upstreams that TestConfigSnapshot adds by
// default, so tests start from a transparent proxy with no upstream data.
func tproxyBaseEvents(extra ...UpdateEvent) []UpdateEvent {
	return append([]UpdateEvent{
		{CorrelationID: "upstream:prepared_query:geo-cache"},
		{CorrelationID: "discovery-chain:db"},
		{CorrelationID: "upstream-target:db.default.default.dc1:db"},
		{CorrelationID: meshConfigEntryID, Result: &structs.ConfigEntryResponse{}},
	}, extra...)
}

func intentionUpstreamsEvent(names ...string) UpdateEvent {
	var svcs structs.ServiceList
	for _, n := range names {
		svcs = append(svcs, structs.NewServiceName(n, nil))
	}
	return UpdateEvent{CorrelationID: intentionUpstreamsID, Result: &structs.IndexedServiceList{Services: svcs}}
}

func peeredUpstreamsEvent(psns ...structs.PeeredServiceName) UpdateEvent {
	return UpdateEvent{CorrelationID: peeredUpstreamsID, Result: &structs.IndexedPeeredServiceList{Services: psns}}
}

func testChain(t *testing.T, name string, resolvers ...*structs.ServiceResolverConfigEntry) *structs.CompiledDiscoveryChain {
	set := configentry.NewDiscoveryChainSet()
	set.AddResolvers(resolvers...)
	return discoverychain.TestCompileConfigEntries(t, name, "default", "default", "dc1", connect.TestClusterID+".consul", nil, set)
}

func chainEvent(name string, chain *structs.CompiledDiscoveryChain) UpdateEvent {
	uid := NewUpstreamIDFromServiceName(structs.NewServiceName(name, nil))
	return UpdateEvent{CorrelationID: "discovery-chain:" + uid.String(), Result: &structs.DiscoveryChainResponse{Chain: chain}}
}

func targetEndpointsEvent(upstream, targetID string, nodes structs.CheckServiceNodes) UpdateEvent {
	uid := NewUpstreamIDFromServiceName(structs.NewServiceName(upstream, nil))
	return UpdateEvent{
		CorrelationID: "upstream-target:" + targetID + ":" + uid.String(),
		Result:        &structs.IndexedCheckServiceNodes{Nodes: nodes},
	}
}

func oneNode(svc string) structs.CheckServiceNodes {
	return structs.CheckServiceNodes{{
		Node:    &structs.Node{Node: "n1", Address: "10.0.0.1", Datacenter: "dc1"},
		Service: &structs.NodeService{Service: svc, Port: 8080},
	}}
}

func TestConnectProxy_UpstreamListsSetFlags(t *testing.T) {
	t.Run("unset until the lists arrive", func(t *testing.T) {
		snap := TestConfigSnapshot(t, tproxyNodeServiceNoUpstreams, tproxyBaseEvents())
		require.True(t, snap.Valid(), "precondition: the snapshot is publishable before the upstream lists arrive")
		require.False(t, snap.ConnectProxy.IntentionUpstreamsSet)
		require.False(t, snap.ConnectProxy.PeeredUpstreamsSet)
	})

	t.Run("set by empty lists and preserved by Clone", func(t *testing.T) {
		snap := TestConfigSnapshot(t, tproxyNodeServiceNoUpstreams, tproxyBaseEvents(
			intentionUpstreamsEvent(),
			peeredUpstreamsEvent(),
		))
		for _, s := range []*ConfigSnapshot{snap, snap.Clone()} {
			require.True(t, s.ConnectProxy.IntentionUpstreamsSet)
			require.True(t, s.ConnectProxy.PeeredUpstreamsSet)
		}
	})
}

func TestConfigSnapshot_ConnectProxyUpstreamsMissing(t *testing.T) {
	var (
		aChain = testChain(t, "a")
		bChain = testChain(t, "b")
		// "a" redirects to "b": the chain's own ID is not one of its targets.
		redirectChain = testChain(t, "a", &structs.ServiceResolverConfigEntry{
			Kind:     structs.ServiceResolver,
			Name:     "a",
			Redirect: &structs.ServiceResolverRedirect{Service: "b"},
		})
		failoverChain = testChain(t, "a", &structs.ServiceResolverConfigEntry{
			Kind:     structs.ServiceResolver,
			Name:     "a",
			Failover: map[string]structs.ServiceResolverFailover{"*": {Service: "c"}},
		})
		// Fails over to dc2 through a remote mesh gateway: both the dc2 target's
		// endpoints and the gateway's are fetched from dc2.
		remoteFailoverChain = discoverychain.TestCompileConfigEntries(t, "a", "default", "default", "dc1", connect.TestClusterID+".consul",
			func(req *discoverychain.CompileRequest) {
				req.OverrideMeshGateway.Mode = structs.MeshGatewayModeRemote
			},
			func() *configentry.DiscoveryChainSet {
				set := configentry.NewDiscoveryChainSet()
				set.AddResolvers(&structs.ServiceResolverConfigEntry{
					Kind:     structs.ServiceResolver,
					Name:     "a",
					Failover: map[string]structs.ServiceResolverFailover{"*": {Datacenters: []string{"dc2"}}},
				})
				return set
			}())

		peered    = structs.PeeredServiceName{ServiceName: structs.NewServiceName("p", nil), Peer: "cloud"}
		peeredUID = NewUpstreamIDFromPeeredServiceName(peered)
		localGW   = GatewayKey{Partition: "default", Datacenter: "dc1"}.String()
	)
	require.Contains(t, remoteFailoverChain.Targets, "a.default.default.dc2")
	require.Equal(t, structs.MeshGatewayModeRemote, remoteFailoverChain.Targets["a.default.default.dc2"].MeshGateway.Mode)

	type tcase struct {
		nsFn   func(*structs.NodeService)
		events []UpdateEvent
		expect []string
	}

	tproxy := func(expect []string, extra ...UpdateEvent) tcase {
		return tcase{nsFn: tproxyNodeServiceNoUpstreams, events: tproxyBaseEvents(extra...), expect: expect}
	}
	// explicit uses the default fixture: explicit "db" and "upstream_socket"
	// (discovery chain) and "geo-cache" (prepared query) upstreams.
	socketChain := testChain(t, "upstream_socket")
	explicit := func(expect []string, extra ...UpdateEvent) tcase {
		events := append([]UpdateEvent{
			{CorrelationID: meshConfigEntryID, Result: &structs.ConfigEntryResponse{}},
			// The fixture also has an explicit unix-socket upstream; complete it.
			chainEvent("upstream_socket", socketChain),
			targetEndpointsEvent("upstream_socket", socketChain.ID(), oneNode("upstream_socket")),
		}, extra...)
		return tcase{events: events, expect: expect}
	}

	cases := map[string]tcase{
		"transparent proxy before the upstream lists arrive": tproxy(
			[]string{intentionUpstreamsID, peeredUpstreamsID},
		),
		"no upstreams at all": tproxy(nil,
			intentionUpstreamsEvent(), peeredUpstreamsEvent(),
		),
		"intention upstreams without discovery chains": tproxy(
			[]string{"discovery-chain:a", "discovery-chain:b"},
			intentionUpstreamsEvent("a", "b"), peeredUpstreamsEvent(),
		),
		"chain without endpoints": tproxy(
			[]string{"b/b.default.default.dc1"},
			intentionUpstreamsEvent("a", "b"), peeredUpstreamsEvent(),
			chainEvent("a", aChain), chainEvent("b", bChain),
			targetEndpointsEvent("a", "a.default.default.dc1", oneNode("a")),
		),
		"everything loaded": tproxy(nil,
			intentionUpstreamsEvent("a", "b"), peeredUpstreamsEvent(),
			chainEvent("a", aChain), chainEvent("b", bChain),
			targetEndpointsEvent("a", "a.default.default.dc1", oneNode("a")),
			targetEndpointsEvent("b", "b.default.default.dc1", oneNode("b")),
		),
		"an empty endpoint answer counts as loaded": tproxy(nil,
			intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
			chainEvent("a", aChain),
			targetEndpointsEvent("a", "a.default.default.dc1", structs.CheckServiceNodes{}),
		),
		// Failover targets only change EDS content, which is never removed
		// from a resumed Envoy, so they must not hold the push.
		"failover target endpoints do not hold the push": tproxy(nil,
			intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
			chainEvent("a", failoverChain),
			targetEndpointsEvent("a", "a.default.default.dc1", oneNode("a")),
		),
		// Remote watches fail for as long as dc2 is unreachable; waiting on
		// them would hold every stream for the full timeout.
		"remote datacenter failover and mesh gateway endpoints do not hold the push": tproxy(nil,
			intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
			chainEvent("a", remoteFailoverChain),
			targetEndpointsEvent("a", "a.default.default.dc1", oneNode("a")),
		),
		"redirected chain also needs its own endpoints for the virtual IP match": tproxy(
			[]string{"a/a.default.default.dc1"},
			intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
			chainEvent("a", redirectChain),
			targetEndpointsEvent("a", "b.default.default.dc1", oneNode("b")),
		),
		"redirected chain fully loaded": tproxy(nil,
			intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
			chainEvent("a", redirectChain),
			targetEndpointsEvent("a", "b.default.default.dc1", oneNode("b")),
			targetEndpointsEvent("a", "a.default.default.dc1", oneNode("a")),
		),
		"peered upstream before endpoints, trust bundle and local gateways arrive": tproxy(
			[]string{peerTrustBundleIDPrefix + "cloud", upstreamPeerWatchIDPrefix + peeredUID.String()},
			intentionUpstreamsEvent(), peeredUpstreamsEvent(peered),
		),
		"peered upstream loaded": tproxy(nil,
			intentionUpstreamsEvent(), peeredUpstreamsEvent(peered),
			UpdateEvent{CorrelationID: upstreamPeerWatchIDPrefix + peeredUID.String(), Result: &structs.IndexedCheckServiceNodes{Nodes: oneNode("p")}},
			UpdateEvent{CorrelationID: peerTrustBundleIDPrefix + "cloud", Result: &pbpeering.TrustBundleReadResponse{
				Bundle: &pbpeering.PeeringTrustBundle{PeerName: "cloud", TrustDomain: "cloud.consul", RootPEMs: []string{"pem"}},
			}},
			UpdateEvent{CorrelationID: "mesh-gateway:" + localGW, Result: &structs.IndexedCheckServiceNodes{}},
		),
		"peer without a trust bundle is loaded, not missing": tproxy(nil,
			intentionUpstreamsEvent(), peeredUpstreamsEvent(peered),
			UpdateEvent{CorrelationID: upstreamPeerWatchIDPrefix + peeredUID.String(), Result: &structs.IndexedCheckServiceNodes{}},
			UpdateEvent{CorrelationID: peerTrustBundleIDPrefix + "cloud", Result: &pbpeering.TrustBundleReadResponse{}},
			UpdateEvent{CorrelationID: "mesh-gateway:" + localGW, Result: &structs.IndexedCheckServiceNodes{}},
		),
		"explicit upstreams fully loaded": explicit(nil),
		// An explicit upstream has a dedicated listener and clusters that
		// exist without endpoints.
		"explicit service upstream endpoints do not hold the push": explicit(nil,
			UpdateEvent{CorrelationID: "upstream-target:db.default.default.dc1:db"},
		),
		"explicit service upstream without a chain": explicit(
			[]string{"discovery-chain:db"},
			UpdateEvent{CorrelationID: "discovery-chain:db"},
			UpdateEvent{CorrelationID: "upstream-target:db.default.default.dc1:db"},
		),
		"explicit prepared query results do not hold the push": explicit(nil,
			UpdateEvent{CorrelationID: "upstream:prepared_query:geo-cache"},
		),
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			snap := TestConfigSnapshot(t, tc.nsFn, tc.events)
			require.True(t, snap.Valid())
			require.Equal(t, tc.expect, snap.ConnectProxyUpstreamsMissing())
			require.Equal(t, tc.expect, snap.Clone().ConnectProxyUpstreamsMissing(), "must hold for the clone xDS receives")
		})
	}

	t.Run("other kinds are never reported", func(t *testing.T) {
		for _, kind := range []structs.ServiceKind{
			structs.ServiceKindIngressGateway,
			structs.ServiceKindTerminatingGateway,
			structs.ServiceKindMeshGateway,
			structs.ServiceKindAPIGateway,
		} {
			require.Nil(t, (&ConfigSnapshot{Kind: kind}).ConnectProxyUpstreamsMissing(), kind)
		}
	})
}

// TestResetWatchesFromChain_KeepsEndpointsOfRetainedTargets covers the
// steady-state variant of that problem: a discovery-chain update (for example a
// service-resolver change) restarts the target watches. Endpoints of targets
// that remain in the chain must survive until the new watch answers, because a
// transparent proxy derives virtual IPs such as the Kubernetes ClusterIP from
// them. Endpoints of targets that left the chain must be removed.
func TestResetWatchesFromChain_KeepsEndpointsOfRetainedTargets(t *testing.T) {
	const (
		aTarget = "a.default.default.dc1"
		cTarget = "c.default.default.dc1"
	)
	uid := NewUpstreamIDFromServiceName(structs.NewServiceName("a", nil))
	withFailover := testChain(t, "a", &structs.ServiceResolverConfigEntry{
		Kind:     structs.ServiceResolver,
		Name:     "a",
		Failover: map[string]structs.ServiceResolverFailover{"*": {Service: "c"}},
	})
	plain := testChain(t, "a")

	loaded := tproxyBaseEvents(
		intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
		chainEvent("a", withFailover),
		targetEndpointsEvent("a", aTarget, oneNode("a")),
		targetEndpointsEvent("a", cTarget, oneNode("c")),
	)

	t.Run("retained targets keep endpoints, removed targets are pruned", func(t *testing.T) {
		snap := TestConfigSnapshot(t, tproxyNodeServiceNoUpstreams, append(loaded, chainEvent("a", plain)))

		require.Equal(t, oneNode("a"), snap.ConnectProxy.WatchedUpstreamEndpoints[uid][aTarget])
		require.NotContains(t, snap.ConnectProxy.WatchedUpstreamEndpoints[uid], cTarget)
		require.Contains(t, snap.ConnectProxy.WatchedUpstreams[uid], aTarget, "the retained target is watched again")
		require.NotContains(t, snap.ConnectProxy.WatchedUpstreams[uid], cTarget)
		require.Nil(t, snap.ConnectProxyUpstreamsMissing())
	})

	t.Run("the restarted watch replaces the retained endpoints", func(t *testing.T) {
		fresh := structs.CheckServiceNodes{{
			Node:    &structs.Node{Node: "n2", Address: "10.0.0.2", Datacenter: "dc1"},
			Service: &structs.NodeService{Service: "a", Port: 8080},
		}}
		snap := TestConfigSnapshot(t, tproxyNodeServiceNoUpstreams, append(loaded,
			chainEvent("a", withFailover),
			targetEndpointsEvent("a", aTarget, fresh),
		))
		require.Equal(t, fresh, snap.ConnectProxy.WatchedUpstreamEndpoints[uid][aTarget])
		require.Equal(t, oneNode("c"), snap.ConnectProxy.WatchedUpstreamEndpoints[uid][cTarget])
	})

	t.Run("a subset filter change under the same target ID keeps endpoints until the new answer", func(t *testing.T) {
		subsetChain := func(filter string) *structs.CompiledDiscoveryChain {
			return testChain(t, "a", &structs.ServiceResolverConfigEntry{
				Kind:          structs.ServiceResolver,
				Name:          "a",
				DefaultSubset: "v1",
				Subsets:       map[string]structs.ServiceResolverSubset{"v1": {Filter: filter}},
			})
		}
		before, after := subsetChain(`Service.Meta.version == "1"`), subsetChain(`Service.Meta.version == "2"`)
		require.Equal(t, before.ID(), after.ID())
		targetID := "v1.a.default.default.dc1"
		require.Contains(t, after.Targets, targetID)

		snap := TestConfigSnapshot(t, tproxyNodeServiceNoUpstreams, tproxyBaseEvents(
			intentionUpstreamsEvent("a"), peeredUpstreamsEvent(),
			chainEvent("a", before),
			targetEndpointsEvent("a", targetID, oneNode("a")),
			targetEndpointsEvent("a", before.ID(), oneNode("a")),
			chainEvent("a", after),
		))
		require.Equal(t, oneNode("a"), snap.ConnectProxy.WatchedUpstreamEndpoints[uid][targetID])
	})
}

// BenchmarkConnectProxyUpstreamsMissing measures the completeness check at the
// scale of a large mesh (thousands of transparent-proxy upstreams). The
// xDS gate evaluates it once per snapshot until a stream's first push is sent.
func BenchmarkConnectProxyUpstreamsMissing(b *testing.B) {
	const upstreams = 2500
	// The fixture helpers take go-testing-interface's T, which *testing.B does
	// not implement.
	rt := &testinginterface.RuntimeT{}
	var names []string
	for i := 0; i < upstreams; i++ {
		names = append(names, fmt.Sprintf("svc-%04d", i))
	}
	// The list must arrive first: chains for unknown upstreams are discarded.
	events := tproxyBaseEvents(peeredUpstreamsEvent(), intentionUpstreamsEvent(names...))
	for _, name := range names {
		chain := discoverychain.TestCompileConfigEntries(rt, name, "default", "default", "dc1", connect.TestClusterID+".consul", nil, nil)
		events = append(events,
			chainEvent(name, chain),
			targetEndpointsEvent(name, chain.ID(), oneNode(name)),
		)
	}
	snap := TestConfigSnapshot(rt, tproxyNodeServiceNoUpstreams, events)
	require.Nil(b, snap.ConnectProxyUpstreamsMissing())

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = snap.ConnectProxyUpstreamsMissing()
	}
}
