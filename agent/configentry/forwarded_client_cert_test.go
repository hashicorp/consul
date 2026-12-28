// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package configentry

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/acl"
	"github.com/hashicorp/consul/agent/structs"
)

func TestResolveServiceConfig_ForwardedClientCert(t *testing.T) {
	sid := structs.NewServiceID("sid", nil)

	resolve := func(t *testing.T, sd *structs.ServiceConfigEntry, pd *structs.ProxyConfigEntry) *structs.ServiceConfigResponse {
		t.Helper()
		set := &ResolvedServiceConfigSet{
			ServiceDefaults: map[structs.ServiceID]*structs.ServiceConfigEntry{sid: sd},
		}
		if pd != nil {
			set.ProxyDefaults = map[string]*structs.ProxyConfigEntry{
				acl.DefaultEnterpriseMeta().PartitionOrDefault(): pd,
			}
		}
		got, err := ComputeResolvedServiceConfig(&structs.ServiceConfigRequest{Name: "sid"}, set, nil)
		require.NoError(t, err)
		return got
	}

	t.Run("service-defaults value reaches the response", func(t *testing.T) {
		got := resolve(t, &structs.ServiceConfigEntry{
			Name: "sid",
			ForwardedClientCert: &structs.ForwardedClientCertConfig{
				TrustedSources: []structs.ForwardedClientCertSource{{Name: "gw"}},
			},
		}, nil)
		require.NotNil(t, got.ForwardedClientCert)
		require.Len(t, got.ForwardedClientCert.TrustedSources, 1)
		require.Equal(t, "gw", got.ForwardedClientCert.TrustedSources[0].Name)
	})

	t.Run("unset stays unset", func(t *testing.T) {
		require.Nil(t, resolve(t, &structs.ServiceConfigEntry{Name: "sid"}, nil).ForwardedClientCert)
	})

	t.Run("an empty list is the same as unset", func(t *testing.T) {
		got := resolve(t, &structs.ServiceConfigEntry{
			Name:                "sid",
			ForwardedClientCert: &structs.ForwardedClientCertConfig{},
		}, nil)
		require.Nil(t, got.ForwardedClientCert)
	})

	// proxy-defaults is mesh-wide. The trust decision is per service, so there
	// is no way to trust a gateway for every service at once.
	t.Run("proxy-defaults cannot supply it", func(t *testing.T) {
		got := resolve(t, &structs.ServiceConfigEntry{Name: "sid"}, &structs.ProxyConfigEntry{
			Config: map[string]interface{}{"forwarded_client_cert": map[string]interface{}{
				"trusted_sources": []interface{}{map[string]interface{}{"name": "gw"}},
			}},
		})
		require.Nil(t, got.ForwardedClientCert)
	})

	t.Run("the response does not alias the config entry", func(t *testing.T) {
		entry := &structs.ServiceConfigEntry{
			Name: "sid",
			ForwardedClientCert: &structs.ForwardedClientCertConfig{
				TrustedSources: []structs.ForwardedClientCertSource{{Name: "gw"}},
			},
		}
		got := resolve(t, entry, nil)
		got.ForwardedClientCert.TrustedSources[0].Name = "mutated"
		require.Equal(t, "gw", entry.ForwardedClientCert.TrustedSources[0].Name)
	})
}

func TestMergeServiceConfig_ForwardedClientCert(t *testing.T) {
	trusted := &structs.ForwardedClientCertConfig{
		TrustedSources: []structs.ForwardedClientCertSource{{Name: "gw"}},
	}

	t.Run("copied from the resolved defaults", func(t *testing.T) {
		got, err := MergeServiceConfig(
			&structs.ServiceConfigResponse{ForwardedClientCert: trusted},
			&structs.NodeService{
				ID: "foo-proxy", Service: "foo-proxy",
				Proxy: structs.ConnectProxyConfig{DestinationServiceName: "foo", DestinationServiceID: "foo"},
			})
		require.NoError(t, err)
		require.Equal(t, trusted, got.Proxy.ForwardedClientCert)
		// A copy, so a later change to one proxy's snapshot cannot reach another.
		got.Proxy.ForwardedClientCert.TrustedSources[0].Name = "mutated"
		require.Equal(t, "gw", trusted.TrustedSources[0].Name)
	})

	// A registration comes from whoever can register a service. Trusting a
	// gateway has to come only from service-defaults, so a registration cannot
	// grant it to itself.
	t.Run("a registration cannot set it", func(t *testing.T) {
		got, err := MergeServiceConfig(
			&structs.ServiceConfigResponse{},
			&structs.NodeService{
				ID: "foo-proxy", Service: "foo-proxy",
				Proxy: structs.ConnectProxyConfig{
					DestinationServiceName: "foo", DestinationServiceID: "foo",
					ForwardedClientCert: trusted,
				},
			})
		require.NoError(t, err)
		require.Nil(t, got.Proxy.ForwardedClientCert)
	})
}
