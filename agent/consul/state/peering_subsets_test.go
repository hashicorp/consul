// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/go-memdb"

	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/proto/private/pbpeering"
	"github.com/hashicorp/consul/sdk/testutil"
)

func TestStateStore_ExportedServicesForPeer_Subsets(t *testing.T) {
	s := NewStateStore(nil)

	var lastIdx uint64
	lastIdx++
	require.NoError(t, s.CASetConfig(lastIdx, &structs.CAConfiguration{
		Provider:  "consul",
		ClusterID: connect.TestClusterID,
	}))

	lastIdx++
	require.NoError(t, s.PeeringWrite(lastIdx, &pbpeering.PeeringWriteRequest{
		Peering: &pbpeering.Peering{ID: testUUID(), Name: "my-peering"},
	}))
	_, p, err := s.PeeringRead(nil, Query{Value: "my-peering"})
	require.NoError(t, err)
	require.NotNil(t, p)

	web := structs.NewServiceName("web", structs.DefaultEnterpriseMetaInDefaultPartition())

	ensure := func(t *testing.T, entry structs.ConfigEntry) {
		t.Helper()
		require.NoError(t, entry.Normalize())
		require.NoError(t, entry.Validate())
		lastIdx++
		require.NoError(t, s.EnsureConfigEntry(lastIdx, entry))
	}

	resolver := func(redirect *structs.ServiceResolverRedirect, subsets ...string) *structs.ServiceResolverConfigEntry {
		defined := make(map[string]structs.ServiceResolverSubset, len(subsets))
		for _, name := range subsets {
			defined[name] = structs.ServiceResolverSubset{Filter: "Service.Meta.version == " + name}
		}
		return &structs.ServiceResolverConfigEntry{
			Kind:     structs.ServiceResolver,
			Name:     "web",
			Subsets:  defined,
			Redirect: redirect,
		}
	}

	exports := func(subsets ...string) *structs.ExportedServicesConfigEntry {
		svc := structs.ExportedService{
			Name:      "web",
			Consumers: []structs.ServiceConsumer{{Peer: "my-peering"}},
		}
		for _, name := range subsets {
			svc.Subsets = append(svc.Subsets, structs.ExportedServiceSubset{Name: name})
		}
		return &structs.ExportedServicesConfigEntry{Name: "default", Services: []structs.ExportedService{svc}}
	}

	advertised := func(t *testing.T, ws memdb.WatchSet) []string {
		t.Helper()
		_, list, err := s.ExportedServicesForPeer(ws, p.ID, "dc1")
		require.NoError(t, err)
		info, ok := list.DiscoChains[web]
		require.True(t, ok, "web should be exported as a discovery chain")
		return info.Subsets
	}

	ws := memdb.NewWatchSet()

	testutil.RunStep(t, "subsets the resolver does not define are not advertised", func(t *testing.T) {
		ensure(t, resolver(nil, "v1", "v2"))
		ensure(t, exports("v1", "ghost"))
		require.Equal(t, []string{"v1"}, advertised(t, ws))
	})

	testutil.RunStep(t, "wildcard advertises every defined subset, sorted", func(t *testing.T) {
		ensure(t, exports("*"))
		require.Equal(t, []string{"v1", "v2"}, advertised(t, memdb.NewWatchSet()))
	})

	testutil.RunStep(t, "editing the resolver fires the watch and updates the result", func(t *testing.T) {
		ws := memdb.NewWatchSet()
		require.Equal(t, []string{"v1", "v2"}, advertised(t, ws))

		ensure(t, resolver(nil, "v1", "v2", "v3"))
		require.True(t, watchFired(ws))
		require.Equal(t, []string{"v1", "v2", "v3"}, advertised(t, memdb.NewWatchSet()))
	})

	testutil.RunStep(t, "a redirecting resolver advertises nothing", func(t *testing.T) {
		// A TCP service exported to a peer can't add new chain targets, so the redirect needs HTTP.
		ensure(t, &structs.ProxyConfigEntry{
			Kind:   structs.ProxyDefaults,
			Name:   structs.ProxyConfigGlobal,
			Config: map[string]interface{}{"protocol": "http"},
		})
		ensure(t, resolver(&structs.ServiceResolverRedirect{Service: "other"}, "v1", "v2"))
		require.Empty(t, advertised(t, memdb.NewWatchSet()))
	})

	testutil.RunStep(t, "an export without subsets advertises nothing", func(t *testing.T) {
		ensure(t, resolver(nil, "v1", "v2"))
		ensure(t, exports())
		require.Empty(t, advertised(t, memdb.NewWatchSet()))
	})
}

func TestExportedDiscoveryChainInfo_EqualSubsets(t *testing.T) {
	a := structs.ExportedDiscoveryChainInfo{Protocol: "http", Subsets: []string{"v1"}}
	require.True(t, a.Equal(structs.ExportedDiscoveryChainInfo{Protocol: "http", Subsets: []string{"v1"}}))
	require.False(t, a.Equal(structs.ExportedDiscoveryChainInfo{Protocol: "http", Subsets: []string{"v1", "v2"}}))
	require.False(t, a.Equal(structs.ExportedDiscoveryChainInfo{Protocol: "http"}))
}
