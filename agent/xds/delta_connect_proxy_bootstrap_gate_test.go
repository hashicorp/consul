// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_discovery_v3 "github.com/envoyproxy/go-control-plane/envoy/service/discovery/v3"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/acl"
	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/consul/discoverychain"
	"github.com/hashicorp/consul/agent/netutil"
	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/envoyextensions/xdscommon"
	"github.com/hashicorp/consul/sdk/testutil"
)

// These tests cover a transparent proxy whose xDS stream lands on a
// server that has no proxycfg state for it yet must not be sent a config built
// before its upstream discovery chains and endpoints have loaded. With
// MeshDestinationsOnly such a config has no outbound listener, and delta xDS
// would remove the listener and every upstream cluster Envoy already holds.

const (
	tproxyGateTestUpstreams = 50
	tproxyOutboundListener  = "outbound_listener:127.0.0.1:15001"
)

func mockAgentBindAddr(t *testing.T) {
	t.Helper()
	orig := netutil.GetAgentBindAddrFunc
	netutil.GetAgentBindAddrFunc = netutil.GetMockGetAgentBindAddrFunc("0.0.0.0")
	t.Cleanup(func() { netutil.GetAgentBindAddrFunc = orig })
}

// tproxyMeshOnlyEvents returns the proxycfg events for a transparent proxy with
// MeshDestinationsOnly and n intention-inferred upstreams. When chainsLoaded is
// false only the intention-upstreams list has arrived, which is what a server
// with no prior state for the proxy publishes ~200ms after Valid().
func tproxyMeshOnlyEvents(t *testing.T, n int, chainsLoaded bool) []proxycfg.UpdateEvent {
	events := []proxycfg.UpdateEvent{
		// Drop the explicit upstreams from the base fixture.
		{CorrelationID: "upstream:prepared_query:geo-cache"},
		{CorrelationID: "discovery-chain:db"},
		{CorrelationID: "upstream-target:db.default.default.dc1:db"},
		{
			CorrelationID: "mesh",
			Result: &structs.ConfigEntryResponse{Entry: &structs.MeshConfigEntry{
				TransparentProxy: structs.TransparentProxyMeshConfig{MeshDestinationsOnly: true},
			}},
		},
		{CorrelationID: "peered-upstreams", Result: &structs.IndexedPeeredServiceList{}},
		{CorrelationID: "intention-upstreams-destination", Result: &structs.IndexedServiceList{}},
	}

	var svcs structs.ServiceList
	for i := 0; i < n; i++ {
		svcs = append(svcs, structs.NewServiceName(fmt.Sprintf("svc-%03d", i), nil))
	}
	events = append(events, proxycfg.UpdateEvent{
		CorrelationID: "intention-upstreams",
		Result:        &structs.IndexedServiceList{Services: svcs},
	})

	if !chainsLoaded {
		return events
	}
	for i, sn := range svcs {
		uid := proxycfg.NewUpstreamIDFromServiceName(sn)
		vip := fmt.Sprintf("240.0.0.%d", i+1)
		chain := discoverychain.TestCompileConfigEntries(t, sn.Name, "default", "default", "dc1",
			connect.TestClusterID+".consul", func(req *discoverychain.CompileRequest) {
				req.AutoVirtualIPs = []string{vip}
			}, nil)
		events = append(events,
			proxycfg.UpdateEvent{
				CorrelationID: "discovery-chain:" + uid.String(),
				Result:        &structs.DiscoveryChainResponse{Chain: chain},
			},
			proxycfg.UpdateEvent{
				CorrelationID: "upstream-target:" + chain.ID() + ":" + uid.String(),
				Result: &structs.IndexedCheckServiceNodes{Nodes: structs.CheckServiceNodes{{
					Node:    &structs.Node{Node: "n1", Address: fmt.Sprintf("10.1.0.%d", i+1), Datacenter: "dc1"},
					Service: &structs.NodeService{Service: sn.Name, Port: 8080},
				}}},
			},
		)
	}
	return events
}

func tproxyNodeService(ns *structs.NodeService) {
	ns.Proxy.Mode = structs.ProxyModeTransparent
	ns.Proxy.Upstreams = nil
}

func tproxyMeshOnlySnapshot(t *testing.T, chainsLoaded bool) *proxycfg.ConfigSnapshot {
	return proxycfg.TestConfigSnapshot(t, tproxyNodeService, tproxyMeshOnlyEvents(t, tproxyGateTestUpstreams, chainsLoaded))
}

func resourceVersionsFor(t *testing.T, snap *proxycfg.ConfigSnapshot) map[string]map[string]string {
	t.Helper()
	logger := testutil.Logger(t)
	res, err := getEnvoyConfiguration(snap, logger, nil, false)
	require.NoError(t, err)
	idx := xdscommon.IndexResources(logger, res)
	require.NoError(t, populateChildIndexMap(idx))
	v, err := computeResourceVersions(idx)
	require.NoError(t, err)
	return v
}

type deltaExchange struct {
	upserted map[string][]string
	removed  map[string][]string
}

// drainAndACK plays Envoy: it ACKs every response until the server goes quiet
// and records what was upserted and removed, by type.
func drainAndACK(t *testing.T, envoy *TestEnvoy) deltaExchange {
	t.Helper()
	out := deltaExchange{upserted: map[string][]string{}, removed: map[string][]string{}}
	for {
		select {
		case resp := <-envoy.deltaStream.sendCh:
			for _, r := range resp.Resources {
				out.upserted[resp.TypeUrl] = append(out.upserted[resp.TypeUrl], r.Name)
			}
			out.removed[resp.TypeUrl] = append(out.removed[resp.TypeUrl], resp.RemovedResources...)
			var nonce uint64
			_, err := fmt.Sscanf(resp.Nonce, "%x", &nonce)
			require.NoError(t, err)
			envoy.SendDeltaReqACK(t, resp.TypeUrl, nonce)
		case <-time.After(300 * time.Millisecond):
			return out
		}
	}
}

func countUpstreamClusterNames(names []string) int {
	n := 0
	for _, name := range names {
		if strings.HasPrefix(name, "svc-") {
			n++
		}
	}
	return n
}

func newTProxyGateScenario(t *testing.T) (*testServerScenario, structs.ServiceID) {
	aclResolve := func(string) (acl.Authorizer, error) { return acl.RootAuthorizer("manage"), nil }
	scenario := newTestServerDeltaScenario(t, aclResolve, "web-sidecar-proxy", "", 0)
	sid := structs.NewServiceID("web-sidecar-proxy", nil)
	scenario.mgr.RegisterProxy(t, sid)
	return scenario, sid
}

// sendInitialRequests opens CDS and LDS on the stream. With envoyHas set it
// models a resumed stream: Envoy advertises what it already holds.
func sendInitialRequests(t *testing.T, envoy *TestEnvoy, envoyHas map[string]map[string]string) {
	t.Helper()
	for _, typeURL := range []string{xdscommon.ClusterType, xdscommon.ListenerType} {
		req := &envoy_discovery_v3.DeltaDiscoveryRequest{}
		if envoyHas != nil {
			req.InitialResourceVersions = envoyHas[typeURL]
		}
		envoy.SendDeltaReq(t, typeURL, req)
	}
	assertDeltaChanBlocked(t, envoy.deltaStream.sendCh)
}

// TestNewServer_ConnectProxyBootstrapGateEnvOverride checks that NewServer, the
// only writer of Server.ConnectProxyBootstrapGateTimeout in the running binary,
// honors the break-glass environment variable.
func TestNewServer_ConnectProxyBootstrapGateEnvOverride(t *testing.T) {
	cases := map[string]struct {
		env    string
		expect time.Duration
	}{
		"unset uses the default": {env: "", expect: DefaultConnectProxyBootstrapGateTimeout},
		"override":               {env: "5s", expect: 5 * time.Second},
		"negative disables":      {env: "-1s", expect: -1 * time.Second},
		"malformed falls back":   {env: "soon", expect: DefaultConnectProxyBootstrapGateTimeout},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvConnectProxyBootstrapGateTimeout, tc.env)
			s := NewServer("node-1", testutil.Logger(t), nil, nil, nil)
			require.Equal(t, tc.expect, s.ConnectProxyBootstrapGateTimeout)
			require.Equal(t, DefaultBootstrapGateTimeout, s.BootstrapGateTimeout,
				"the api-gateway gate must not be affected")
		})
	}
}

func TestServer_DeltaAggregatedResources_v3_ConnectProxyResumedStreamWaitsForUpstreams(t *testing.T) {
	mockAgentBindAddr(t)

	full := tproxyMeshOnlySnapshot(t, true)
	partial := tproxyMeshOnlySnapshot(t, false)
	require.True(t, partial.Valid())

	envoyHas := resourceVersionsFor(t, full)
	require.Contains(t, envoyHas[xdscommon.ListenerType], tproxyOutboundListener)

	scenario, sid := newTProxyGateScenario(t)
	mgr, envoy := scenario.mgr, scenario.envoy
	sendInitialRequests(t, envoy, envoyHas)

	testutil.RunStep(t, "nothing is pushed while upstream chains are loading", func(t *testing.T) {
		mgr.DeliverConfig(t, sid, partial)
		got := drainAndACK(t, envoy)
		require.Empty(t, got.removed[xdscommon.ListenerType], "must not remove listeners Envoy already holds")
		require.Empty(t, got.removed[xdscommon.ClusterType], "must not remove clusters Envoy already holds")
		require.Empty(t, got.upserted)
	})

	testutil.RunStep(t, "the complete snapshot is pushed without removals", func(t *testing.T) {
		mgr.DeliverConfig(t, sid, full)
		got := drainAndACK(t, envoy)
		require.NotContains(t, got.removed[xdscommon.ListenerType], tproxyOutboundListener)
		require.Zero(t, countUpstreamClusterNames(got.removed[xdscommon.ClusterType]))
	})
}

func TestServer_DeltaAggregatedResources_v3_ConnectProxyColdStreamFirstPushIsComplete(t *testing.T) {
	mockAgentBindAddr(t)

	scenario, sid := newTProxyGateScenario(t)
	mgr, envoy := scenario.mgr, scenario.envoy
	sendInitialRequests(t, envoy, nil)

	mgr.DeliverConfig(t, sid, tproxyMeshOnlySnapshot(t, false))
	require.Empty(t, drainAndACK(t, envoy).upserted, "a partial config must not be a cold Envoy's first config")

	mgr.DeliverConfig(t, sid, tproxyMeshOnlySnapshot(t, true))
	got := drainAndACK(t, envoy)
	require.Contains(t, got.upserted[xdscommon.ListenerType], tproxyOutboundListener)
	require.Equal(t, tproxyGateTestUpstreams, countUpstreamClusterNames(got.upserted[xdscommon.ClusterType]))
}

func TestServer_DeltaAggregatedResources_v3_ConnectProxyGateReleasesOnTimeout(t *testing.T) {
	mockAgentBindAddr(t)
	t.Setenv(EnvConnectProxyBootstrapGateTimeout, "50ms")

	full := tproxyMeshOnlySnapshot(t, true)
	scenario, sid := newTProxyGateScenario(t)
	mgr, envoy := scenario.mgr, scenario.envoy
	sendInitialRequests(t, envoy, resourceVersionsFor(t, full))

	// Past the deadline the server pushes what it has rather than leaving the
	// stream without config forever. This is the documented degraded path.
	mgr.DeliverConfig(t, sid, tproxyMeshOnlySnapshot(t, false))
	got := drainAndACK(t, envoy)
	require.Contains(t, got.removed[xdscommon.ListenerType], tproxyOutboundListener)
}

func TestServer_DeltaAggregatedResources_v3_ConnectProxyGateDisabledByEnv(t *testing.T) {
	mockAgentBindAddr(t)
	t.Setenv(EnvConnectProxyBootstrapGateTimeout, "-1s")

	full := tproxyMeshOnlySnapshot(t, true)
	scenario, sid := newTProxyGateScenario(t)
	mgr, envoy := scenario.mgr, scenario.envoy
	sendInitialRequests(t, envoy, resourceVersionsFor(t, full))

	mgr.DeliverConfig(t, sid, tproxyMeshOnlySnapshot(t, false))
	got := drainAndACK(t, envoy)
	require.Contains(t, got.removed[xdscommon.ListenerType], tproxyOutboundListener,
		"with the gate disabled the pre-fix behaviour is restored")
	require.Equal(t, tproxyGateTestUpstreams, countUpstreamClusterNames(got.removed[xdscommon.ClusterType]))
}

// TestListeners_TProxyChainUpdateKeepsClusterIPMatch covers the steady-state
// variant: a service-resolver/router change re-fires the
// discovery-chain watch for one upstream. The Kubernetes ClusterIP the app dials
// is learned from that upstream's endpoints, so the outbound filter chain must
// keep matching it while the endpoint watch restarts.
func TestListeners_TProxyChainUpdateKeepsClusterIPMatch(t *testing.T) {
	mockAgentBindAddr(t)

	const clusterIP = "10.96.0.10"
	sn := structs.NewServiceName("svc-000", nil)
	uid := proxycfg.NewUpstreamIDFromServiceName(sn)
	chain := discoverychain.TestCompileConfigEntries(t, sn.Name, "default", "default", "dc1",
		connect.TestClusterID+".consul", func(req *discoverychain.CompileRequest) {
			req.AutoVirtualIPs = []string{"240.0.0.1"}
		}, nil)

	events := tproxyMeshOnlyEvents(t, 0, false)
	events = append(events,
		proxycfg.UpdateEvent{CorrelationID: "intention-upstreams", Result: &structs.IndexedServiceList{Services: structs.ServiceList{sn}}},
		proxycfg.UpdateEvent{CorrelationID: "discovery-chain:" + uid.String(), Result: &structs.DiscoveryChainResponse{Chain: chain}},
		proxycfg.UpdateEvent{CorrelationID: "upstream-target:" + chain.ID() + ":" + uid.String(), Result: &structs.IndexedCheckServiceNodes{
			Nodes: structs.CheckServiceNodes{{
				Node: &structs.Node{Node: "n1", Address: "10.1.0.1", Datacenter: "dc1"},
				Service: &structs.NodeService{Service: sn.Name, Port: 8080, TaggedAddresses: map[string]structs.ServiceAddress{
					"virtual": {Address: clusterIP, Port: 80},
				}},
			}},
		}},
	)

	outboundPrefixes := func(snap *proxycfg.ConfigSnapshot) []string {
		res, err := getEnvoyConfiguration(snap, testutil.Logger(t), nil, false)
		require.NoError(t, err)
		var out []string
		for _, m := range res[xdscommon.ListenerType] {
			l := m.(*envoy_listener_v3.Listener)
			if l.Name != tproxyOutboundListener {
				continue
			}
			for _, fc := range l.FilterChains {
				for _, pr := range fc.GetFilterChainMatch().GetPrefixRanges() {
					out = append(out, pr.AddressPrefix)
				}
			}
		}
		sort.Strings(out)
		return out
	}

	before := proxycfg.TestConfigSnapshot(t, tproxyNodeService, events)
	require.Equal(t, []string{clusterIP, "240.0.0.1"}, outboundPrefixes(before))

	after := proxycfg.TestConfigSnapshot(t, tproxyNodeService, append(events, proxycfg.UpdateEvent{
		CorrelationID: "discovery-chain:" + uid.String(),
		Result:        &structs.DiscoveryChainResponse{Chain: chain},
	}))
	require.Equal(t, []string{clusterIP, "240.0.0.1"}, outboundPrefixes(after),
		"the ClusterIP match must survive a discovery-chain update")
}
