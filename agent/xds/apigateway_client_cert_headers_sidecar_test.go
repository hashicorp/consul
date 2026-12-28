// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"sort"
	"strings"
	"testing"

	xdsmatcher "github.com/cncf/xds/go/xds/type/matcher/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_matching_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/common/matching/v3"
	envoy_header_mutation_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/acl"
	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/netutil"
	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/envoyextensions/xdscommon"
	"github.com/hashicorp/consul/sdk/testutil"
)

const (
	headerMutationFilterName = "envoy.filters.http.header_mutation"
	matchDelegateFilterName  = "envoy.filters.http.match_delegate"
)

// mockBindAddr stops the dual-stack check from calling the agent HTTP API.
func mockBindAddr(t *testing.T) {
	t.Helper()
	orig := netutil.GetAgentBindAddrFunc
	netutil.GetAgentBindAddrFunc = netutil.GetMockGetAgentBindAddrFunc("0.0.0.0")
	t.Cleanup(func() { netutil.GetAgentBindAddrFunc = orig })
}

// sidecarPublicListener generates the sidecar's public listener for an HTTP
// service. mutateSnap can adjust the snapshot before the resources are built.
func sidecarPublicListener(t *testing.T, forwarded *structs.ForwardedClientCertConfig, events []proxycfg.UpdateEvent, mutateSnap func(*proxycfg.ConfigSnapshot)) *envoy_listener_v3.Listener {
	t.Helper()
	mockBindAddr(t)

	snap := proxycfg.TestConfigSnapshot(t, func(ns *structs.NodeService) {
		ns.Proxy.Config["protocol"] = "http"
		ns.Proxy.ForwardedClientCert = forwarded
	}, events)
	if mutateSnap != nil {
		mutateSnap(snap)
	}

	g := NewResourceGenerator(testutil.Logger(t), nil, true)
	resources, err := g.AllResourcesFromSnapshot(snap)
	require.NoError(t, err)

	for _, msg := range resources[xdscommon.ListenerType] {
		l := msg.(*envoy_listener_v3.Listener)
		if l.Name == "public_listener:0.0.0.0:9999" {
			require.Len(t, l.FilterChains, 1)
			require.Len(t, l.FilterChains[0].Filters, 1)
			return l
		}
	}
	t.Fatal("public listener not generated")
	return nil
}

// sidecarPublicHCM returns the HTTP connection manager of the public listener.
func sidecarPublicHCM(t *testing.T, forwarded *structs.ForwardedClientCertConfig, events []proxycfg.UpdateEvent) *envoy_http_v3.HttpConnectionManager {
	t.Helper()
	l := sidecarPublicListener(t, forwarded, events, nil)
	var hcm envoy_http_v3.HttpConnectionManager
	require.NoError(t, l.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(&hcm))
	return &hcm
}

func httpFilterNames(hcm *envoy_http_v3.HttpConnectionManager) []string {
	var names []string
	for _, f := range hcm.HttpFilters {
		names = append(names, f.Name)
	}
	return names
}

func sidecarRouteRemoves(t *testing.T, hcm *envoy_http_v3.HttpConnectionManager) []string {
	t.Helper()
	rc := hcm.GetRouteConfig()
	require.NotNil(t, rc)
	require.Len(t, rc.VirtualHosts, 1)
	require.Len(t, rc.VirtualHosts[0].Routes, 1)
	return rc.VirtualHosts[0].Routes[0].RequestHeadersToRemove
}

// guardMutations returns the headers a guard filter removes.
func guardRemovedHeaders(t *testing.T, mutations *envoy_header_mutation_v3.HeaderMutation) []string {
	t.Helper()
	var out []string
	for _, m := range mutations.GetMutations().GetRequestMutations() {
		out = append(out, m.GetRemove())
	}
	return out
}

// Test 9: with no trusted gateway the sidecar behaves as before for XFCC, and
// removes the gateway headers from every caller.
func TestSidecarClientCertHeaderGuardDefault(t *testing.T) {
	for name, forwarded := range map[string]*structs.ForwardedClientCertConfig{
		"unset": nil,
		"empty": {},
	} {
		t.Run(name, func(t *testing.T) {
			hcm := sidecarPublicHCM(t, forwarded, nil)

			// The guard runs before authorization, and is a plain removal.
			names := httpFilterNames(hcm)
			require.Equal(t, headerMutationFilterName, names[0], "guard must be the first filter: %v", names)
			require.NotContains(t, names, matchDelegateFilterName)

			var mutations envoy_header_mutation_v3.HeaderMutation
			require.NoError(t, hcm.HttpFilters[0].GetTypedConfig().UnmarshalTo(&mutations))
			require.ElementsMatch(t, clientCertHeaders, guardRemovedHeaders(t, &mutations))

			// Existing behaviour is unchanged: XFCC is still built for
			// authorization and removed before the application.
			require.Equal(t, envoy_http_v3.HttpConnectionManager_APPEND_FORWARD, hcm.ForwardClientCertDetails)
			require.Contains(t, sidecarRouteRemoves(t, hcm), "x-forwarded-client-cert")
		})
	}
}

// Test 5 and 6: only the listed gateway skips the removal. Everyone else still
// has the headers removed, so an ordinary workload cannot inject them.
func TestSidecarClientCertHeaderGuardTrustedGateway(t *testing.T) {
	gwA := structs.ForwardedClientCertSource{Name: "gw-a", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("", "edge")}
	gwB := structs.ForwardedClientCertSource{Name: "gw-b"}
	hcm := sidecarPublicHCM(t, &structs.ForwardedClientCertConfig{
		TrustedSources: []structs.ForwardedClientCertSource{gwB, gwA},
	}, nil)

	names := httpFilterNames(hcm)
	require.Equal(t, matchDelegateFilterName, names[0], "guard must be the first filter: %v", names)

	var delegate envoy_matching_v3.ExtensionWithMatcher
	require.NoError(t, hcm.HttpFilters[0].GetTypedConfig().UnmarshalTo(&delegate))

	// The wrapped filter still removes all headers; it is skipped only on match.
	require.Equal(t, headerMutationFilterName, delegate.GetExtensionConfig().GetName())
	var mutations envoy_header_mutation_v3.HeaderMutation
	require.NoError(t, delegate.GetExtensionConfig().GetTypedConfig().UnmarshalTo(&mutations))
	require.ElementsMatch(t, clientCertHeaders, guardRemovedHeaders(t, &mutations))

	// Skip happens only for an exact URI SAN match on the listed gateways, built
	// from this datacenter and trust domain. Sorted, so pushes are stable.
	matchers := delegate.GetXdsMatcher().GetMatcherList().GetMatchers()
	require.Len(t, matchers, 1)
	require.Equal(t, "skip", matchers[0].GetOnMatch().GetAction().GetName())

	var exact []string
	for _, p := range matchers[0].GetPredicate().GetOrMatcher().GetPredicate() {
		require.Equal(t, "envoy.matching.inputs.uri_san", p.GetSinglePredicate().GetInput().GetName())
		_, isExact := p.GetSinglePredicate().GetValueMatch().GetMatchPattern().(*xdsmatcher.StringMatcher_Exact)
		require.True(t, isExact, "must be an exact match, never a prefix or regex")
		exact = append(exact, p.GetSinglePredicate().GetValueMatch().GetExact())
	}
	// Exact IDs, sorted. Built with the same helper the mesh uses for leaf
	// certs, so the partition appears exactly when the edition supports it.
	id := func(src structs.ForwardedClientCertSource) string {
		return connect.SpiffeIDService{
			Host: connect.TestTrustDomain, Partition: src.PartitionOrDefault(), Namespace: src.NamespaceOrDefault(),
			Datacenter: "dc1", Service: src.Name,
		}.URI().String()
	}
	want := []string{id(gwB), id(gwA)}
	sort.Strings(want)
	require.Equal(t, want, exact)
	for _, e := range exact {
		require.True(t, strings.HasPrefix(e, "spiffe://"+connect.TestTrustDomain+"/"))
	}

	// XFCC handling is unchanged by trusting a gateway: still removed before the
	// application. Only the dedicated headers are passed.
	require.Contains(t, sidecarRouteRemoves(t, hcm), "x-forwarded-client-cert")
}

// A single trusted gateway needs no OR matcher.
func TestSidecarClientCertHeaderGuardSingleGateway(t *testing.T) {
	hcm := sidecarPublicHCM(t, &structs.ForwardedClientCertConfig{
		TrustedSources: []structs.ForwardedClientCertSource{{Name: "gw"}},
	}, nil)

	var delegate envoy_matching_v3.ExtensionWithMatcher
	require.NoError(t, hcm.HttpFilters[0].GetTypedConfig().UnmarshalTo(&delegate))
	pred := delegate.GetXdsMatcher().GetMatcherList().GetMatchers()[0].GetPredicate()
	require.NotNil(t, pred.GetSinglePredicate())
	require.Contains(t, pred.GetSinglePredicate().GetValueMatch().GetExact(), "/svc/gw")
}

// The mesh-wide switch that turns XFCC off does not turn the guard off: the
// gateway headers are still removed from untrusted callers.
func TestSidecarClientCertHeaderGuardSurvivesMeshSanitize(t *testing.T) {
	events := []proxycfg.UpdateEvent{{
		CorrelationID: "mesh",
		Result: &structs.ConfigEntryResponse{
			Entry: &structs.MeshConfigEntry{
				HTTP: &structs.MeshHTTPConfig{SanitizeXForwardedClientCert: true},
			},
		},
	}}
	hcm := sidecarPublicHCM(t, nil, events)

	// Mesh-wide sanitizing removes XFCC generation, as before ...
	require.Equal(t, envoy_http_v3.HttpConnectionManager_SANITIZE, hcm.ForwardClientCertDetails)
	// ... but the guard is still there, first.
	require.Equal(t, headerMutationFilterName, httpFilterNames(hcm)[0])
}

// Test 10 and the L4 case: a TCP service has no HTTP filter chain, so nothing
// is added to it.
func TestSidecarClientCertHeaderGuardTCPUnchanged(t *testing.T) {
	mockBindAddr(t)
	snap := proxycfg.TestConfigSnapshot(t, func(ns *structs.NodeService) {
		ns.Proxy.ForwardedClientCert = &structs.ForwardedClientCertConfig{
			TrustedSources: []structs.ForwardedClientCertSource{{Name: "gw"}},
		}
	}, nil)
	g := NewResourceGenerator(testutil.Logger(t), nil, true)
	resources, err := g.AllResourcesFromSnapshot(snap)
	require.NoError(t, err)
	for _, msg := range resources[xdscommon.ListenerType] {
		l := msg.(*envoy_listener_v3.Listener)
		for _, chain := range l.FilterChains {
			for _, f := range chain.Filters {
				require.NotEqual(t, "envoy.filters.network.http_connection_manager", f.Name,
					"public listener %s of a TCP service must not gain an HTTP filter chain", l.Name)
			}
		}
	}
}
