// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package peerstream

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/go-memdb"

	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/featuregate"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/proto/private/pbservice"
)

func TestCreateDiscoChainHealth_AdvertisesSubsets(t *testing.T) {
	gateways := &pbservice.IndexedCheckServiceNodes{
		Nodes: []*pbservice.CheckServiceNode{{
			Node:    &pbservice.Node{Node: "gw-node"},
			Service: &pbservice.NodeService{Kind: "mesh-gateway", Service: "mesh-gateway", Address: "10.0.0.1", Port: 8443},
		}},
	}
	sn := structs.NewServiceName("web", structs.DefaultEnterpriseMetaInDefaultPartition())

	got := createDiscoChainHealth("peer-b", "dc1", "td.consul", sn,
		structs.ExportedDiscoveryChainInfo{Protocol: "http", Subsets: []string{"v1", "v2"}}, gateways)

	meta := got.Nodes[0].Service.Connect.PeerMeta
	require.Equal(t, []string{connect.PeeredServiceSNI("web", "default", "default", "peer-b", "td.consul")}, meta.SNI)
	require.Len(t, meta.Subsets, 2)
	require.Equal(t, "v1", meta.Subsets[0].Name)
	require.Equal(t, "v1.web.default.default.peer-b.external.td.consul", meta.Subsets[0].SNI)
	require.Equal(t, "v2", meta.Subsets[1].Name)
	require.Equal(t, "v2.web.default.default.peer-b.external.td.consul", meta.Subsets[1].SNI)
}

func TestCreateDiscoChainHealth_NoSubsets(t *testing.T) {
	gateways := &pbservice.IndexedCheckServiceNodes{
		Nodes: []*pbservice.CheckServiceNode{{
			Node:    &pbservice.Node{Node: "gw-node"},
			Service: &pbservice.NodeService{Kind: "mesh-gateway", Service: "mesh-gateway", Address: "10.0.0.1", Port: 8443},
		}},
	}
	sn := structs.NewServiceName("web", structs.DefaultEnterpriseMetaInDefaultPartition())

	got := createDiscoChainHealth("peer-b", "dc1", "td.consul", sn,
		structs.ExportedDiscoveryChainInfo{Protocol: "http"}, gateways)

	require.Empty(t, got.Nodes[0].Service.Connect.PeerMeta.Subsets)
}

func TestSubscriptionManager_peeringSubsetsEnabled(t *testing.T) {
	publish := func(store *featuregate.Store, index uint64, enabled bool) {
		store.Publish(featuregate.Snapshot{
			StatusIndex: index,
			Features:    map[string]bool{featuregate.PeeringSubsetFailover.String(): enabled},
		})
	}

	t.Run("nil gate is disabled", func(t *testing.T) {
		m := &subscriptionManager{}
		require.False(t, m.peeringSubsetsEnabled(memdb.NewWatchSet()))
	})

	t.Run("follows the gate and wakes the watch set when it changes", func(t *testing.T) {
		store := &featuregate.Store{}
		publish(store, 1, false)
		m := &subscriptionManager{config: Config{FeatureGates: store}}

		ws := memdb.NewWatchSet()
		require.False(t, m.peeringSubsetsEnabled(ws))

		publish(store, 2, true)
		require.False(t, ws.Watch(time.After(time.Second)), "a gate change must fire the watch set")
		require.True(t, m.peeringSubsetsEnabled(memdb.NewWatchSet()))
	})
}
