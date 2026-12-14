// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package peering_exports

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/test-integ/topoutil"
	"github.com/hashicorp/consul/test/integration/consul-container/libs/utils"
	"github.com/hashicorp/consul/testing/deployer/sprawl/sprawltest"
	"github.com/hashicorp/consul/testing/deployer/topology"
)

const (
	peerToDC2 = "to-dc2" // dc1's name for its peering with dc2
	peerToDC1 = "to-dc1" // dc2's name for its peering with dc1

	nsA = "ns-a" // namespace of the redirected service (enterprise only)
	nsB = "ns-b" // namespace covered by a wildcard export (enterprise only)

	errPeerRedirect = "contains cross-peer resolver redirect"
)

// Test_PeerExport_CrossPeerRedirectValidation verifies how exported-services interacts with
// service-resolver redirects to a peer on a real pair of peered clusters:
//
//   - A service that is exported to a peer must not redirect to a peer (by design: the
//     exporting mesh gateway cannot forward the importing peer's traffic to another peer).
//   - A wildcard export of one namespace must not affect a redirect in another namespace.
//     Before the fix, listDiscoveryChainNamesTxn merged the pending config entry into the
//     wildcard namespace's chain list regardless of its namespace, so the resolver was
//     falsely rejected with "peer exported service ... contains cross-peer resolver redirect".
func Test_PeerExport_CrossPeerRedirectValidation(t *testing.T) {
	t.Parallel()

	namespaces := []string{"default"}
	if utils.IsEnterprise() {
		namespaces = append(namespaces, nsA, nsB)
	}

	newCluster := func(name string) *topology.Cluster {
		return &topology.Cluster{
			Enterprise: utils.IsEnterprise(),
			Name:       name,
			Datacenter: name,
			Nodes:      topoutil.NewTopologyServerSet(name+"-server", 1, []string{name, "wan"}, nil),
			Partitions: []*topology.Partition{{Name: "default", Namespaces: namespaces}},
		}
	}

	sp := sprawltest.Launch(t, &topology.Config{
		Images: utils.TargetImages(),
		Networks: []*topology.Network{
			{Name: "dc1"},
			{Name: "dc2"},
			{Name: "wan", Type: "wan"},
		},
		Clusters: []*topology.Cluster{newCluster("dc1"), newCluster("dc2")},
		Peerings: []*topology.Peering{{
			Dialing:   topology.PeerCluster{Name: "dc1", Partition: "default", PeerName: peerToDC2},
			Accepting: topology.PeerCluster{Name: "dc2", Partition: "default", PeerName: peerToDC1},
		}},
	})

	client, err := sp.APIClientForCluster("dc1", "")
	require.NoError(t, err)
	entries := client.ConfigEntries()

	ns := func(name string) string {
		if !utils.IsEnterprise() {
			return ""
		}
		return name
	}
	write := func(entry api.ConfigEntry) error {
		_, _, err := entries.Set(entry, nil)
		return err
	}
	exportWildcard := func(namespace string) *api.ExportedServicesConfigEntry {
		return &api.ExportedServicesConfigEntry{
			Name: "default",
			Services: []api.ExportedService{{
				Name:      "*",
				Namespace: ns(namespace),
				Consumers: []api.ServiceConsumer{{Peer: peerToDC2}},
			}},
		}
	}
	exportByName := func(name, namespace string) *api.ExportedServicesConfigEntry {
		return &api.ExportedServicesConfigEntry{
			Name: "default",
			Services: []api.ExportedService{{
				Name:      name,
				Namespace: ns(namespace),
				Consumers: []api.ServiceConsumer{{Peer: peerToDC2}},
			}},
		}
	}
	redirect := func(name, namespace string, meta map[string]string) *api.ServiceResolverConfigEntry {
		return &api.ServiceResolverConfigEntry{
			Kind:      api.ServiceResolver,
			Name:      name,
			Namespace: ns(namespace),
			Meta:      meta,
			Redirect: &api.ServiceResolverRedirect{
				Service:   name,
				Namespace: ns(namespace),
				Peer:      peerToDC2,
			},
		}
	}
	// reset removes the exported-services entry first: a peer redirect on an exported
	// service cannot be deleted-and-recreated in arbitrary order otherwise.
	reset := func(t *testing.T, name, namespace string) {
		t.Helper()
		_, err := entries.Delete(api.ExportedServices, "default", nil)
		require.NoError(t, err)
		for _, kind := range []string{api.ServiceResolver, api.ServiceDefaults} {
			_, err := entries.Delete(kind, name, &api.WriteOptions{Namespace: ns(namespace)})
			require.NoError(t, err)
		}
	}

	// These run sequentially against the same cluster pair; each starts from a clean slate.
	t.Run("redirect to a peer is accepted when nothing is exported", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", "default") })
		require.NoError(t, write(redirect("web", "default", nil)))
	})

	t.Run("redirect to a peer is rejected when the service is exported by name", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", "default") })
		require.NoError(t, write(exportByName("web", "default")))
		require.ErrorContains(t, write(redirect("web", "default", nil)), errPeerRedirect)
	})

	t.Run("redirect to a peer is rejected when the service's namespace is exported by wildcard", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", "default") })
		require.NoError(t, write(exportWildcard("default")))
		require.ErrorContains(t, write(redirect("web", "default", nil)), errPeerRedirect)
	})

	t.Run("exporting a service with a peer redirect is rejected", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", "default") })
		require.NoError(t, write(redirect("web", "default", nil)))
		require.ErrorContains(t, write(exportByName("web", "default")), errPeerRedirect)
	})

	if !utils.IsEnterprise() {
		return
	}

	t.Run("wildcard export of another namespace does not block a peer redirect", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", nsA) })
		require.NoError(t, write(exportWildcard(nsB)))
		require.NoError(t, write(redirect("web", nsA, nil)))

		// Later changes to the redirected service must keep working too.
		require.NoError(t, write(redirect("web", nsA, map[string]string{"edited": "true"})))
		require.NoError(t, write(&api.ServiceConfigEntry{
			Kind:      api.ServiceDefaults,
			Name:      "web",
			Namespace: nsA,
			Protocol:  "http",
		}))
	})

	t.Run("wildcard export of another namespace can be added while a peer redirect exists", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", nsA) })
		require.NoError(t, write(redirect("web", nsA, nil)))
		require.NoError(t, write(exportWildcard(nsB)))
		require.NoError(t, write(redirect("web", nsA, map[string]string{"edited": "true"})))
	})

	t.Run("wildcard export of the same namespace still blocks a peer redirect", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", nsA) })
		require.NoError(t, write(exportWildcard(nsA)))
		require.ErrorContains(t, write(redirect("web", nsA, nil)), errPeerRedirect)
	})

	t.Run("wildcard export of the same namespace cannot be added while a peer redirect exists", func(t *testing.T) {
		t.Cleanup(func() { reset(t, "web", nsA) })
		require.NoError(t, write(redirect("web", nsA, nil)))
		require.ErrorContains(t, write(exportWildcard(nsA)), errPeerRedirect)
	})
}
