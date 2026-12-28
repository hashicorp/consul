// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"fmt"
	"strings"
	"testing"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/hashicorp/consul/acl"
	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/envoyextensions/xdscommon"
	"github.com/hashicorp/consul/sdk/testutil"
	"github.com/stretchr/testify/require"
)

func TestAPIGatewayFrontendValidationStrict(t *testing.T) {
	ref := structs.ResourceReference{
		Kind:           structs.FileSystemCertificate,
		Name:           "client-ca",
		EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("prod", "payments"),
	}
	context := &envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext: &envoy_tls_v3.CommonTlsContext{},
	}
	validation := &structs.APIGatewayFrontendTLSValidation{
		Mode:              structs.APIGatewayFrontendValidationAllowValidOnly,
		CACertificateRefs: []structs.ResourceReference{ref},
	}

	require.NoError(t, applyAPIGatewayFrontendValidation(context, validation))
	require.True(t, context.RequireClientCertificate.Value)
	require.True(t, context.GetDisableStatelessSessionResumption())
	require.True(t, context.GetDisableStatefulSessionResumption())
	require.Equal(t,
		fmt.Sprintf("gateway-client-ca/%s/%s/client-ca", ref.PartitionOrDefault(), ref.NamespaceOrDefault()),
		context.CommonTlsContext.GetValidationContextSdsSecretConfig().Name,
	)
}

func TestAPIGatewayFrontendValidationAbsentPreservesSessionResumption(t *testing.T) {
	context := &envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext: &envoy_tls_v3.CommonTlsContext{},
	}
	require.NoError(t, applyAPIGatewayFrontendValidation(context, nil))
	require.Nil(t, context.SessionTicketKeysType)
	require.False(t, context.GetDisableStatefulSessionResumption())
}

func TestAPIGatewayFrontendValidationFallback(t *testing.T) {
	ref := structs.ResourceReference{
		Kind:           structs.FileSystemCertificate,
		Name:           "client-ca",
		EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("prod", "payments"),
	}
	context := &envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext: &envoy_tls_v3.CommonTlsContext{},
	}
	validation := &structs.APIGatewayFrontendTLSValidation{
		Mode:              structs.APIGatewayFrontendValidationAllowInsecureFallback,
		CACertificateRefs: []structs.ResourceReference{ref},
	}

	require.NoError(t, applyAPIGatewayFrontendValidation(context, validation))
	// A client certificate is optional.
	require.False(t, context.RequireClientCertificate.Value)
	// Session resumption stays disabled so a resumed session cannot skip
	// validation against the current CA bundle.
	require.True(t, context.GetDisableStatelessSessionResumption())
	require.True(t, context.GetDisableStatefulSessionResumption())

	// A presented but untrusted certificate must not fail the handshake, while
	// the CA bundle is still supplied so verification status is computed.
	combined := context.CommonTlsContext.GetCombinedValidationContext()
	require.NotNil(t, combined)
	require.Equal(t,
		envoy_tls_v3.CertificateValidationContext_ACCEPT_UNTRUSTED,
		combined.GetDefaultValidationContext().GetTrustChainVerification(),
	)
	require.Equal(t,
		fmt.Sprintf("gateway-client-ca/%s/%s/client-ca", ref.PartitionOrDefault(), ref.NamespaceOrDefault()),
		combined.GetValidationContextSdsSecretConfig().GetName(),
	)
}

func TestAPIGatewayFrontendValidationStrictVerifiesTrustChain(t *testing.T) {
	context := &envoy_tls_v3.DownstreamTlsContext{
		CommonTlsContext: &envoy_tls_v3.CommonTlsContext{},
	}
	require.NoError(t, applyAPIGatewayFrontendValidation(context, &structs.APIGatewayFrontendTLSValidation{
		Mode:              structs.APIGatewayFrontendValidationAllowValidOnly,
		CACertificateRefs: []structs.ResourceReference{{Kind: structs.FileSystemCertificate, Name: "client-ca"}},
	}))
	require.Nil(t, context.CommonTlsContext.GetCombinedValidationContext())
	require.NotNil(t, context.CommonTlsContext.GetValidationContextSdsSecretConfig())
}

func TestAPIGatewayFrontendValidationRejectsInvalidPolicies(t *testing.T) {
	ref := structs.ResourceReference{Kind: structs.FileSystemCertificate, Name: "client-ca"}
	for name, validation := range map[string]*structs.APIGatewayFrontendTLSValidation{
		"deny all":     {Mode: structs.APIGatewayFrontendValidationDenyAll, CACertificateRefs: []structs.ResourceReference{ref}},
		"unknown mode": {Mode: "Bogus", CACertificateRefs: []structs.ResourceReference{ref}},
		"no ca":        {Mode: structs.APIGatewayFrontendValidationAllowInsecureFallback},
		"multiple cas": {Mode: structs.APIGatewayFrontendValidationAllowInsecureFallback, CACertificateRefs: []structs.ResourceReference{ref, ref}},
	} {
		t.Run(name, func(t *testing.T) {
			context := &envoy_tls_v3.DownstreamTlsContext{CommonTlsContext: &envoy_tls_v3.CommonTlsContext{}}
			require.Error(t, applyAPIGatewayFrontendValidation(context, validation))
		})
	}
}

func TestAPIGatewayFrontendValidationReadyFallback(t *testing.T) {
	ref := structs.ResourceReference{
		Kind:           structs.FileSystemCertificate,
		Name:           "client-ca",
		EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("prod", "payments"),
	}
	snapshot := proxycfg.TestConfigSnapshotAPIGateway(
		t,
		"default",
		nil,
		func(entry *structs.APIGatewayConfigEntry, _ *structs.BoundAPIGatewayConfigEntry) {
			entry.FrontendTLS = &structs.APIGatewayFrontendTLSConfig{
				Default: &structs.APIGatewayFrontendTLSValidation{
					Mode:              structs.APIGatewayFrontendValidationAllowInsecureFallback,
					CACertificateRefs: []structs.ResourceReference{ref},
				},
			}
		},
		nil,
		nil,
		[]proxycfg.UpdateEvent{{
			CorrelationID: "client-ca-certificate-config:" + ref.String(),
			Result: &structs.ConfigEntryResponse{Entry: &structs.FileSystemCertificateConfigEntry{
				Name:           ref.Name,
				Certificate:    "/consul/gateway-certificates/client-ca.crt",
				EnterpriseMeta: ref.EnterpriseMeta,
			}},
		}},
	)

	require.True(t, apiGatewayFrontendValidationReady(snapshot, 443))
	// An unresolved CA must fail closed in fallback mode too.
	snapshot.APIGateway.ClientCACertificates.Clear(ref)
	require.False(t, apiGatewayFrontendValidationReady(snapshot, 443))
}

func TestAPIGatewayClientCASecret(t *testing.T) {
	ref := structs.ResourceReference{
		Kind:           structs.FileSystemCertificate,
		Name:           "client-ca",
		EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("prod", "payments"),
	}
	snapshot := proxycfg.TestConfigSnapshotAPIGateway(
		t,
		"default",
		nil,
		func(entry *structs.APIGatewayConfigEntry, _ *structs.BoundAPIGatewayConfigEntry) {
			entry.FrontendTLS = &structs.APIGatewayFrontendTLSConfig{
				Default: &structs.APIGatewayFrontendTLSValidation{
					Mode:              structs.APIGatewayFrontendValidationAllowValidOnly,
					CACertificateRefs: []structs.ResourceReference{ref},
				},
			}
		},
		nil,
		nil,
		[]proxycfg.UpdateEvent{{
			CorrelationID: "client-ca-certificate-config:" + ref.String(),
			Result: &structs.ConfigEntryResponse{Entry: &structs.FileSystemCertificateConfigEntry{
				Name:           ref.Name,
				Certificate:    "/consul/gateway-certificates/client-ca.crt",
				EnterpriseMeta: ref.EnterpriseMeta,
			}},
		}},
	)

	resources := (&ResourceGenerator{}).secretsFromSnapshotAPIGateway(snapshot)
	require.Len(t, resources, 1)
	secret := resources[0].(*envoy_tls_v3.Secret)
	require.Equal(t,
		fmt.Sprintf("gateway-client-ca/%s/%s/client-ca", ref.PartitionOrDefault(), ref.NamespaceOrDefault()),
		secret.Name,
	)
	require.Equal(t,
		"/consul/gateway-certificates/client-ca.crt",
		secret.GetValidationContext().GetTrustedCa().GetFilename(),
	)
	require.Nil(t, secret.GetTlsCertificate())

	require.True(t, apiGatewayFrontendValidationReady(snapshot, 443))
	snapshot.APIGateway.ClientCACertificates.Clear(ref)
	require.False(t, apiGatewayFrontendValidationReady(snapshot, 443))
	snapshot.APIGateway.GatewayConfig.FrontendTLS.Default = &structs.APIGatewayFrontendTLSValidation{
		Mode: structs.APIGatewayFrontendValidationDenyAll,
	}
	require.False(t, apiGatewayFrontendValidationReady(snapshot, 443))
	snapshot.APIGateway.GatewayConfig.FrontendTLS = nil
	require.True(t, apiGatewayFrontendValidationReady(snapshot, 443))
}

const frontendTLSTestPort = 8443

// frontendTLSTestSnapshot builds an api-gateway snapshot with one TLS-terminating
// HTTP listener bound to an HTTPRoute. A nil validation leaves frontend TLS unset.
func frontendTLSTestSnapshot(t *testing.T, validation *structs.APIGatewayFrontendTLSValidation) *proxycfg.ConfigSnapshot {
	t.Helper()

	var updates []proxycfg.UpdateEvent
	if validation != nil && len(validation.CACertificateRefs) == 1 {
		ref := validation.CACertificateRefs[0]
		updates = append(updates, proxycfg.UpdateEvent{
			CorrelationID: "client-ca-certificate-config:" + ref.String(),
			Result: &structs.ConfigEntryResponse{Entry: &structs.FileSystemCertificateConfigEntry{
				Name:           ref.Name,
				Certificate:    "/consul/gateway-certificates/client-ca.crt",
				EnterpriseMeta: ref.EnterpriseMeta,
			}},
		})
	}

	return proxycfg.TestConfigSnapshotAPIGateway(t, "default", nil,
		func(entry *structs.APIGatewayConfigEntry, bound *structs.BoundAPIGatewayConfigEntry) {
			entry.TLS = structs.GatewayTLSConfig{Enabled: true}
			entry.Listeners = []structs.APIGatewayListener{{
				Name:     "https",
				Protocol: structs.ListenerProtocolHTTP,
				Port:     frontendTLSTestPort,
			}}
			bound.Listeners = []structs.BoundAPIGatewayListener{{
				Name:     "https",
				Protocol: structs.ListenerProtocolHTTP,
				Port:     frontendTLSTestPort,
				Routes:   []structs.ResourceReference{{Kind: structs.HTTPRoute, Name: "route"}},
			}}
			if validation != nil {
				entry.FrontendTLS = &structs.APIGatewayFrontendTLSConfig{Default: validation}
			}
		},
		[]structs.BoundRoute{&structs.HTTPRouteConfigEntry{
			Kind:    structs.HTTPRoute,
			Name:    "route",
			Parents: []structs.ResourceReference{{Kind: structs.APIGateway, Name: "api-gateway"}},
			Rules: []structs.HTTPRouteRule{
				{Matches: []structs.HTTPMatch{{Path: structs.HTTPPathMatch{Match: structs.HTTPPathMatchPrefix, Value: "/a"}}}, Filters: hostileHeaderFilters(), Services: []structs.HTTPService{{Name: "backend"}}},
				{Filters: hostileHeaderFilters(), Services: []structs.HTTPService{{Name: "backend"}}},
			},
		}},
		nil,
		updates,
	)
}

// benignRequestHeader is a request header modifier a route owner may legitimately
// set. It must keep working when the gateway reserves its own headers.
const benignRequestHeader = "x-route-owner-header"

// hostileHeaderFilters is what an HTTPRoute owner could write to make the gateway
// claim a client identity or a verified certificate for any request.
func hostileHeaderFilters() structs.HTTPFilters {
	return structs.HTTPFilters{Headers: []structs.HTTPHeaderFilter{{
		Set: map[string]string{
			ClientCertStatusHeader: ClientCertStatusVerified,
			ClientCertURISANHeader: "spiffe://forged/admin",
			benignRequestHeader:    "kept",
		},
		Add: map[string]string{
			ClientCertSubjectHeader: "CN=forged-admin",
			ClientCertSHA256Header:  "deadbeef",
		},
	}}}
}

func frontendTLSTestValidation(mode structs.APIGatewayFrontendValidationMode) *structs.APIGatewayFrontendTLSValidation {
	return &structs.APIGatewayFrontendTLSValidation{
		Mode: mode,
		CACertificateRefs: []structs.ResourceReference{{
			Kind:           structs.FileSystemCertificate,
			Name:           "client-ca",
			EnterpriseMeta: acl.NewEnterpriseMetaWithPartition("prod", "payments"),
		}},
	}
}

type generatedFrontendTLS struct {
	downstreamTLS []*envoy_tls_v3.DownstreamTlsContext
	httpConnMgrs  []*envoy_http_v3.HttpConnectionManager
	routes        []*envoy_route_v3.RouteConfiguration
}

func generateFrontendTLS(t *testing.T, snap *proxycfg.ConfigSnapshot) generatedFrontendTLS {
	t.Helper()

	resources, err := NewResourceGenerator(testutil.Logger(t), nil, true).AllResourcesFromSnapshot(snap)
	require.NoError(t, err)

	var out generatedFrontendTLS
	for _, msg := range resources[xdscommon.ListenerType] {
		listener := msg.(*envoy_listener_v3.Listener)
		if listener.GetAddress().GetSocketAddress().GetPortValue() != frontendTLSTestPort {
			continue
		}
		for _, chain := range listener.FilterChains {
			var tlsCtx envoy_tls_v3.DownstreamTlsContext
			require.NoError(t, chain.GetTransportSocket().GetTypedConfig().UnmarshalTo(&tlsCtx))
			out.downstreamTLS = append(out.downstreamTLS, &tlsCtx)

			for _, filter := range chain.Filters {
				var hcm envoy_http_v3.HttpConnectionManager
				require.NoError(t, filter.GetTypedConfig().UnmarshalTo(&hcm))
				out.httpConnMgrs = append(out.httpConnMgrs, &hcm)
			}
		}
	}
	for _, msg := range resources[xdscommon.RouteType] {
		out.routes = append(out.routes, msg.(*envoy_route_v3.RouteConfiguration))
	}
	require.NotEmpty(t, out.downstreamTLS, "no TLS filter chain generated for the listener")
	require.NotEmpty(t, out.httpConnMgrs)
	require.NotEmpty(t, out.routes)
	return out
}

func routeRemovesXFCC(route *envoy_route_v3.Route) bool {
	for _, header := range route.RequestHeadersToRemove {
		if strings.EqualFold(header, "x-forwarded-client-cert") {
			return true
		}
	}
	return false
}

func TestAPIGatewayInsecureFallbackListenerConfig(t *testing.T) {
	validation := frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowInsecureFallback)
	got := generateFrontendTLS(t, frontendTLSTestSnapshot(t, validation))

	for _, tlsCtx := range got.downstreamTLS {
		// Server-side TLS stays enabled with the gateway certificate.
		require.NotEmpty(t, tlsCtx.CommonTlsContext.GetTlsCertificates())
		// A client certificate stays optional.
		require.False(t, tlsCtx.RequireClientCertificate.GetValue())
		// A presented but unverifiable certificate must not fail the handshake,
		// while the configured client CA is retained so Envoy still verifies it.
		combined := tlsCtx.CommonTlsContext.GetCombinedValidationContext()
		require.NotNil(t, combined)
		require.Equal(t, envoy_tls_v3.CertificateValidationContext_ACCEPT_UNTRUSTED,
			combined.GetDefaultValidationContext().GetTrustChainVerification())
		ref := validation.CACertificateRefs[0]
		require.Equal(t,
			fmt.Sprintf("gateway-client-ca/%s/%s/client-ca", ref.PartitionOrDefault(), ref.NamespaceOrDefault()),
			combined.GetValidationContextSdsSecretConfig().GetName(),
		)
		// A resumed session must not skip validation against the current CA.
		require.True(t, tlsCtx.GetDisableStatelessSessionResumption())
		require.True(t, tlsCtx.GetDisableStatefulSessionResumption())
	}

	for _, hcm := range got.httpConnMgrs {
		// Any client-supplied XFCC is dropped and a fresh one built from the
		// downstream TLS connection. The presented certificate is forwarded
		// whether or not it verified; the backend decides whether to trust it.
		require.Equal(t, envoy_http_v3.HttpConnectionManager_SANITIZE_SET, hcm.ForwardClientCertDetails)
		details := hcm.SetCurrentClientCertDetails
		require.NotNil(t, details)
		require.True(t, details.GetSubject().GetValue())
		require.True(t, details.Uri)
		require.True(t, details.Dns)
		require.True(t, details.Cert)
		require.False(t, details.Chain)
	}
}

// requestHeaderAdds returns the value a route sets for a request header and
// whether it overwrites any existing value.
func requestHeaderAdds(route *envoy_route_v3.Route, name string) (value string, overwrites bool, found bool) {
	for _, opt := range route.RequestHeadersToAdd {
		if strings.EqualFold(opt.GetHeader().GetKey(), name) {
			// The last one wins in Envoy, so keep scanning.
			value = opt.GetHeader().GetValue()
			overwrites = opt.GetAppendAction() == envoy_core_v3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD
			found = true
		}
	}
	return value, overwrites, found
}

func routeRemovesHeader(route *envoy_route_v3.Route, name string) bool {
	for _, header := range route.RequestHeadersToRemove {
		if strings.EqualFold(header, name) {
			return true
		}
	}
	return false
}

// With AllowInsecureFallback the XFCC built by the HTTP connection manager must
// still reach the sidecar on every route (it is not stripped at the gateway),
// and each route is split on the downstream TLS state so the backend can tell
// verified, unverified and absent client certificates apart.
func TestAPIGatewayInsecureFallbackRoutesForwardXFCC(t *testing.T) {
	validation := frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowInsecureFallback)
	got := generateFrontendTLS(t, frontendTLSTestSnapshot(t, validation))

	var routes int
	for _, config := range got.routes {
		for _, vh := range config.VirtualHosts {
			require.NotEmpty(t, vh.Routes)
			require.Zero(t, len(vh.Routes)%3, "every route must be split three ways")
			for _, route := range vh.Routes {
				routes++
				require.False(t, routeRemovesXFCC(route))
			}
		}
	}
	require.NotZero(t, routes)
}

// The gateway removes any client-supplied copy of its headers and sets them
// from the downstream TLS state only, never representing an unverified or
// missing certificate as authenticated.
func TestAPIGatewayInsecureFallbackClientCertHeaders(t *testing.T) {
	validation := frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowInsecureFallback)
	got := generateFrontendTLS(t, frontendTLSTestSnapshot(t, validation))

	type tlsCase struct {
		presented, validated bool
		status               string
		identity             bool
	}
	order := []tlsCase{
		{true, true, ClientCertStatusVerified, true},
		{true, false, ClientCertStatusUnverified, true},
		{false, false, ClientCertStatusAbsent, false},
	}
	identityVars := map[string]string{
		ClientCertURISANHeader:  "%DOWNSTREAM_PEER_URI_SAN%",
		ClientCertSubjectHeader: "%DOWNSTREAM_PEER_SUBJECT%",
		ClientCertSHA256Header:  "%DOWNSTREAM_PEER_FINGERPRINT_256%",
	}

	var checked int
	for _, config := range got.routes {
		for _, vh := range config.VirtualHosts {
			for i, route := range vh.Routes {
				want := order[i%3]
				tlsMatch := route.Match.GetTlsContext()
				require.NotNil(t, tlsMatch)
				require.Equal(t, want.presented, tlsMatch.GetPresented().GetValue())
				require.Equal(t, want.validated, tlsMatch.GetValidated().GetValue())

				// Whatever the client sent is removed on every copy.
				for _, h := range clientCertHeaders {
					require.True(t, routeRemovesHeader(route, h), "%s must be removed from the request", h)
				}

				status, overwrites, ok := requestHeaderAdds(route, ClientCertStatusHeader)
				require.True(t, ok)
				require.True(t, overwrites)
				require.Equal(t, want.status, status)

				for header, variable := range identityVars {
					value, overwrites, found := requestHeaderAdds(route, header)
					if want.identity {
						// The identity comes from the TLS peer.
						require.True(t, found, "%s missing on %s route", header, want.status)
						require.True(t, overwrites)
						require.Equal(t, variable, value)
					} else {
						// No certificate, no identity.
						require.False(t, found, "%s must not be set without a certificate", header)
					}
				}
				checked++
			}
		}
	}
	require.NotZero(t, checked)
}

// A route owner (for example an HTTPRoute request header modifier) must not be
// able to make the gateway claim a client identity or verification status. The
// route owner's other header modifications keep working. This runs for every
// listener type, because the headers are reserved on the whole gateway.
func TestAPIGatewayRouteOwnerCannotSetClientCertHeaders(t *testing.T) {
	for name, validation := range map[string]*structs.APIGatewayFrontendTLSValidation{
		"no frontend tls":         nil,
		"allow valid only":        frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowValidOnly),
		"allow insecure fallback": frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowInsecureFallback),
	} {
		t.Run(name, func(t *testing.T) {
			got := generateFrontendTLS(t, frontendTLSTestSnapshot(t, validation))

			var routes int
			for _, config := range got.routes {
				for _, vh := range config.VirtualHosts {
					for _, route := range vh.Routes {
						routes++
						// The route owner's unrelated modifier is still applied, so
						// the test is known to exercise the generated routes.
						value, _, found := requestHeaderAdds(route, benignRequestHeader)
						require.True(t, found, "route owner header modifier must still apply")
						require.Equal(t, "kept", value)

						status, _, _ := requestHeaderAdds(route, ClientCertStatusHeader)
						for _, h := range clientCertHeaders {
							for _, opt := range route.RequestHeadersToAdd {
								if strings.EqualFold(opt.GetHeader().GetKey(), h) {
									// Only the gateway's own value for the TLS state of
									// this route copy may remain, never the route owner's.
									require.NotContains(t, []string{"spiffe://forged/admin", "CN=forged-admin", "deadbeef"}, opt.GetHeader().GetValue())
								}
							}
						}
						if validation == nil || validation.Mode == structs.APIGatewayFrontendValidationAllowValidOnly {
							require.Empty(t, status, "no gateway-owned header is set on this listener type")
						} else {
							validated := route.Match.GetTlsContext().GetValidated().GetValue()
							require.Equal(t, validated, status == ClientCertStatusVerified)
						}
					}
				}
			}
			require.NotZero(t, routes)
		})
	}
}

// Only "verified" may mean authenticated, and it must come only from the
// validated route copy.
func TestAPIGatewayInsecureFallbackOnlyValidatedRouteIsVerified(t *testing.T) {
	validation := frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowInsecureFallback)
	got := generateFrontendTLS(t, frontendTLSTestSnapshot(t, validation))

	for _, config := range got.routes {
		for _, vh := range config.VirtualHosts {
			for _, route := range vh.Routes {
				status, _, _ := requestHeaderAdds(route, ClientCertStatusHeader)
				validated := route.Match.GetTlsContext().GetValidated().GetValue()
				require.Equal(t, validated, status == ClientCertStatusVerified)
			}
		}
	}
}

func TestAPIGatewayFrontendXFCCUnchangedOutsideInsecureFallback(t *testing.T) {
	for name, validation := range map[string]*structs.APIGatewayFrontendTLSValidation{
		"no frontend tls":  nil,
		"allow valid only": frontendTLSTestValidation(structs.APIGatewayFrontendValidationAllowValidOnly),
	} {
		t.Run(name, func(t *testing.T) {
			got := generateFrontendTLS(t, frontendTLSTestSnapshot(t, validation))

			for _, hcm := range got.httpConnMgrs {
				// Envoy's default: client-supplied XFCC is stripped, none is sent.
				require.Equal(t, envoy_http_v3.HttpConnectionManager_SANITIZE, hcm.ForwardClientCertDetails)
				require.Nil(t, hcm.SetCurrentClientCertDetails)
			}
			for _, config := range got.routes {
				for _, vh := range config.VirtualHosts {
					for _, route := range vh.Routes {
						require.Nil(t, route.Match.GetTlsContext())
						require.False(t, routeRemovesXFCC(route))
						// The gateway never reports a client certificate here, but
						// it still drops client-supplied copies of its headers so a
						// backend that trusts the gateway cannot be spoofed through
						// this listener.
						for _, h := range clientCertHeaders {
							require.True(t, routeRemovesHeader(route, h), "%s must be removed", h)
							_, _, found := requestHeaderAdds(route, h)
							require.False(t, found, "%s must not be set", h)
						}
					}
				}
			}
		})
	}
}
