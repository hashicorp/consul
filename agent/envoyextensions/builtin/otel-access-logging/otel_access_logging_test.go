// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: MPL-2.0

package otelaccesslogging

import (
	"testing"

	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_tcp_proxy_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/tcp_proxy/v3"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/envoyextensions/extensioncommon"
)

func TestConstructor(t *testing.T) {
	makeArguments := func(overrides map[string]interface{}) map[string]interface{} {
		m := map[string]interface{}{
			"ProxyType":    "connect-proxy",
			"ListenerType": "inbound",
			"Config": AccessLog{
				LogName: "access.log",
				GrpcService: &GrpcService{
					Target: &Target{
						Service: api.CompoundServiceName{
							Name:      "otel-collector",
							Namespace: "default",
							Partition: "default",
						},
					},
				},
			},
		}

		for k, v := range overrides {
			m[k] = v
		}

		return m
	}

	cases := map[string]struct {
		extensionName string
		arguments     map[string]interface{}
		expected      otelAccessLogging
		ok            bool
	}{
		"with no arguments": {
			arguments: nil,
			ok:        false,
		},
		"with an invalid name": {
			arguments:     makeArguments(map[string]interface{}{}),
			extensionName: "bad",
			ok:            false,
		},
		"invalid proxy type": {
			arguments: makeArguments(map[string]interface{}{"ProxyType": "terminating-gateway"}),
			ok:        false,
		},
		"invalid listener": {
			arguments: makeArguments(map[string]interface{}{"ListenerType": "invalid"}),
			ok:        false,
		},
		"default proxy type": {
			arguments: makeArguments(map[string]interface{}{"ProxyType": ""}),
			expected: otelAccessLogging{
				ProxyType:    "connect-proxy",
				ListenerType: "inbound",
				Config: AccessLog{
					LogName: "access.log",
					GrpcService: &GrpcService{
						Target: &Target{
							Service: api.CompoundServiceName{
								Name:      "otel-collector",
								Namespace: "default",
								Partition: "default",
							},
						},
					},
				},
			},
			ok: true,
		},
	}

	for n, tc := range cases {
		t.Run(n, func(t *testing.T) {

			extensionName := api.BuiltinOTELAccessLoggingExtension
			if tc.extensionName != "" {
				extensionName = tc.extensionName
			}

			svc := api.CompoundServiceName{Name: "svc"}
			ext := extensioncommon.RuntimeConfig{
				ServiceName: svc,
				EnvoyExtension: api.EnvoyExtension{
					Name:      extensionName,
					Arguments: tc.arguments,
				},
			}

			e, err := Constructor(ext.EnvoyExtension)

			if tc.ok {
				require.NoError(t, err)
				require.Equal(t, &extensioncommon.BasicEnvoyExtender{Extension: &tc.expected}, e)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestPatchFilter(t *testing.T) {
	makeExtension := func(t *testing.T, listenerType string) *otelAccessLogging {
		t.Helper()

		ext, err := Constructor(api.EnvoyExtension{
			Name: api.BuiltinOTELAccessLoggingExtension,
			Arguments: map[string]any{
				"ProxyType":    "connect-proxy",
				"ListenerType": listenerType,
				"Config": map[string]any{
					"LogName": "otel-logger",
					"GrpcService": map[string]any{
						"Target": map[string]any{
							"URI": "localhost:4317",
						},
					},
				},
			},
		})
		require.NoError(t, err)

		extender, ok := ext.(*extensioncommon.BasicEnvoyExtender)
		require.True(t, ok)

		extension, ok := extender.Extension.(*otelAccessLogging)
		require.True(t, ok)
		return extension
	}

	makeTCPProxyFilter := func(t *testing.T) *envoy_listener_v3.Filter {
		t.Helper()

		filter, err := extensioncommon.MakeFilter("envoy.filters.network.tcp_proxy", &envoy_tcp_proxy_v3.TcpProxy{
			ClusterSpecifier: &envoy_tcp_proxy_v3.TcpProxy_Cluster{Cluster: "db"},
			StatPrefix:       "db",
		})
		require.NoError(t, err)
		return filter
	}

	makeHTTPFilter := func(t *testing.T) *envoy_listener_v3.Filter {
		t.Helper()

		filter, err := extensioncommon.MakeFilter("envoy.filters.network.http_connection_manager", &envoy_http_v3.HttpConnectionManager{
			StatPrefix: "db",
		})
		require.NoError(t, err)
		return filter
	}

	t.Run("adds the access log to a TCP proxy", func(t *testing.T) {
		extension := makeExtension(t, "inbound")
		filter := makeTCPProxyFilter(t)

		patched, ok, err := extension.PatchFilter(extensioncommon.FilterPayload{
			Message:          filter,
			TrafficDirection: extensioncommon.TrafficDirectionInbound,
		})
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "envoy.filters.network.tcp_proxy", patched.Name)

		tcpProxy := extensioncommon.GetTCPProxy(patched)
		require.NotNil(t, tcpProxy)
		require.Len(t, tcpProxy.AccessLog, 1)
		require.Equal(t, "envoy.access_loggers.open_telemetry", tcpProxy.AccessLog[0].Name)
		require.Equal(t, "db", tcpProxy.StatPrefix)
	})

	t.Run("adds the access log to an HTTP connection manager", func(t *testing.T) {
		extension := makeExtension(t, "inbound")
		filter := makeHTTPFilter(t)

		patched, ok, err := extension.PatchFilter(extensioncommon.FilterPayload{
			Message:          filter,
			TrafficDirection: extensioncommon.TrafficDirectionInbound,
		})
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "envoy.filters.network.http_connection_manager", patched.Name)

		hcm, _, err := extensioncommon.GetHTTPConnectionManager(patched)
		require.NoError(t, err)
		require.Len(t, hcm.AccessLog, 1)
		require.Equal(t, "envoy.access_loggers.open_telemetry", hcm.AccessLog[0].Name)
	})

	t.Run("skips filters on the other listener direction", func(t *testing.T) {
		extension := makeExtension(t, "inbound")
		filter := makeTCPProxyFilter(t)

		patched, ok, err := extension.PatchFilter(extensioncommon.FilterPayload{
			Message:          filter,
			TrafficDirection: extensioncommon.TrafficDirectionOutbound,
		})
		require.NoError(t, err)
		require.False(t, ok)
		require.Equal(t, filter, patched)
	})

	t.Run("returns an error for an unknown filter", func(t *testing.T) {
		extension := makeExtension(t, "inbound")
		filter := &envoy_listener_v3.Filter{Name: "envoy.filters.network.rbac"}

		_, ok, err := extension.PatchFilter(extensioncommon.FilterPayload{
			Message:          filter,
			TrafficDirection: extensioncommon.TrafficDirectionInbound,
		})
		require.Error(t, err)
		require.False(t, ok)
	})
}
