// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package structs

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/acl"
)

func TestForwardedClientCertConfig_IsZero(t *testing.T) {
	var nilCfg *ForwardedClientCertConfig
	require.True(t, nilCfg.IsZero())
	require.True(t, (&ForwardedClientCertConfig{}).IsZero())
	require.False(t, (&ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}}}).IsZero())
}

func TestForwardedClientCertConfig_Validate(t *testing.T) {
	cases := map[string]struct {
		cfg *ForwardedClientCertConfig
		err string
	}{
		"nil":   {cfg: nil},
		"empty": {cfg: &ForwardedClientCertConfig{}},
		"one source": {cfg: &ForwardedClientCertConfig{
			TrustedSources: []ForwardedClientCertSource{{Name: "gw"}},
		}},
		"blank name": {
			cfg: &ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "  "}}},
			err: "Name is required",
		},
		"wildcard": {
			cfg: &ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "*"}}},
			err: "wildcard is not allowed",
		},
		"duplicate": {
			cfg: &ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}, {Name: "gw"}}},
			err: "duplicate source",
		},
		"same name, other partition is distinct in enterprise": {
			cfg: &ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{
				{Name: "gw"},
				{Name: "gw2", EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("", "edge")},
			}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.err)
		})
	}
}

func TestForwardedClientCertConfig_Clone(t *testing.T) {
	var nilCfg *ForwardedClientCertConfig
	require.Nil(t, nilCfg.Clone())

	orig := &ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}}}
	clone := orig.Clone()
	require.Equal(t, orig, clone)
	clone.TrustedSources[0].Name = "other"
	require.Equal(t, "gw", orig.TrustedSources[0].Name, "clone must not share the slice")
}

func TestForwardedClientCertConfig_Normalize(t *testing.T) {
	owner := acl.DefaultEnterpriseMeta()
	cfg := &ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: " gw "}}}

	got := cfg.Normalize(owner)
	require.Equal(t, "gw", got.TrustedSources[0].Name)
	require.Equal(t, owner.NamespaceOrDefault(), got.TrustedSources[0].NamespaceOrDefault())
	require.Equal(t, " gw ", cfg.TrustedSources[0].Name, "input is not modified")

	var nilCfg *ForwardedClientCertConfig
	require.Nil(t, nilCfg.Normalize(owner))
}

func TestServiceConfigEntry_ForwardedClientCert(t *testing.T) {
	newEntry := func(fcc *ForwardedClientCertConfig) *ServiceConfigEntry {
		return &ServiceConfigEntry{Kind: ServiceDefaults, Name: "echo", ForwardedClientCert: fcc}
	}

	t.Run("validation is applied", func(t *testing.T) {
		require.NoError(t, newEntry(&ForwardedClientCertConfig{
			TrustedSources: []ForwardedClientCertSource{{Name: "gw"}},
		}).Validate())
		require.ErrorContains(t, newEntry(&ForwardedClientCertConfig{
			TrustedSources: []ForwardedClientCertSource{{Name: "*"}},
		}).Validate(), "wildcard")
	})

	t.Run("clone is deep", func(t *testing.T) {
		e := newEntry(&ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}}})
		c := e.Clone()
		c.ForwardedClientCert.TrustedSources[0].Name = "other"
		require.Equal(t, "gw", e.ForwardedClientCert.TrustedSources[0].Name)
	})

	t.Run("normalize fills the namespace and partition", func(t *testing.T) {
		e := newEntry(&ForwardedClientCertConfig{TrustedSources: []ForwardedClientCertSource{{Name: "gw"}}})
		require.NoError(t, e.Normalize())
		require.Equal(t, acl.DefaultNamespaceName, e.ForwardedClientCert.TrustedSources[0].NamespaceOrDefault())
	})

	t.Run("decodes from the snake_case alias", func(t *testing.T) {
		raw := map[string]interface{}{
			"Kind": "service-defaults",
			"Name": "echo",
			"forwarded_client_cert": map[string]interface{}{
				"trusted_sources": []interface{}{map[string]interface{}{"name": "gw"}},
			},
		}
		entry, err := DecodeConfigEntry(raw)
		require.NoError(t, err)
		sd := entry.(*ServiceConfigEntry)
		require.NotNil(t, sd.ForwardedClientCert)
		require.Equal(t, "gw", sd.ForwardedClientCert.TrustedSources[0].Name)
	})
}
