// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package consul

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/featuregate"
	"github.com/hashicorp/consul/agent/structs"
)

func TestConfigEntry_checkPeeringSubsetGate(t *testing.T) {
	t.Parallel()

	exportsWithSubsets := &structs.ExportedServicesConfigEntry{
		Name: "default",
		Services: []structs.ExportedService{{
			Name:      "web",
			Consumers: []structs.ServiceConsumer{{Peer: "peer-b"}},
			Subsets:   []structs.ExportedServiceSubset{{Name: "v1"}},
		}},
	}
	exportsWithoutSubsets := &structs.ExportedServicesConfigEntry{
		Name: "default",
		Services: []structs.ExportedService{{
			Name:      "web",
			Consumers: []structs.ServiceConsumer{{Peer: "peer-b"}},
		}},
	}
	resolverWithPeerSubset := &structs.ServiceResolverConfigEntry{
		Kind:     structs.ServiceResolver,
		Name:     "web",
		Redirect: &structs.ServiceResolverRedirect{Service: "web", Peer: "peer-b", ServiceSubset: "v1"},
	}
	resolverWithoutPeerSubset := &structs.ServiceResolverConfigEntry{
		Kind:     structs.ServiceResolver,
		Name:     "web",
		Redirect: &structs.ServiceResolverRedirect{Service: "web", Peer: "peer-b"},
	}
	serviceDefaults := &structs.ServiceConfigEntry{Kind: structs.ServiceDefaults, Name: "web"}

	newEndpoint := func(enabled bool) *ConfigEntry {
		store := &featuregate.Store{}
		store.Publish(featuregate.Snapshot{
			StatusIndex: 1,
			Features:    map[string]bool{featuregate.PeeringSubsetFailover.String(): enabled},
		})
		return &ConfigEntry{srv: &Server{featureGateStore: store}}
	}

	t.Run("gate disabled rejects entries that use peering subsets", func(t *testing.T) {
		c := newEndpoint(false)
		for _, entry := range []structs.ConfigEntry{exportsWithSubsets, resolverWithPeerSubset} {
			err := c.checkPeeringSubsetGate(entry)
			require.Error(t, err)
			require.Contains(t, err.Error(), featuregate.PeeringSubsetFailover.String())
		}
	})

	t.Run("gate disabled allows entries that do not use peering subsets", func(t *testing.T) {
		c := newEndpoint(false)
		for _, entry := range []structs.ConfigEntry{exportsWithoutSubsets, resolverWithoutPeerSubset, serviceDefaults} {
			require.NoError(t, c.checkPeeringSubsetGate(entry))
		}
	})

	t.Run("gate enabled allows entries that use peering subsets", func(t *testing.T) {
		c := newEndpoint(true)
		for _, entry := range []structs.ConfigEntry{exportsWithSubsets, resolverWithPeerSubset} {
			require.NoError(t, c.checkPeeringSubsetGate(entry))
		}
	})
}
