// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"strings"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

// Headers an API gateway sets on requests from listeners using the
// AllowInsecureFallback frontend TLS mode (GEP-91). They carry the identity of
// the external client certificate and whether the gateway verified it, because
// x-forwarded-client-cert cannot express verification status: with
// AllowInsecureFallback Envoy writes it for untrusted and expired certificates
// as well.
//
// The gateway always removes any client-supplied copy first, so a value that
// reaches a backend was written by a gateway. Sidecars drop these headers from
// every caller except the gateways a service explicitly trusts.
const (
	// ClientCertStatusHeader is "verified" when the client certificate chained
	// to the configured CA, "unverified" when a certificate was presented but
	// did not verify, and "absent" when none was presented. Only "verified"
	// means the gateway authenticated the client.
	ClientCertStatusHeader = "x-consul-client-cert-status"
	// ClientCertURISANHeader holds the URI SAN(s) of the presented certificate.
	ClientCertURISANHeader = "x-consul-client-cert-uri-san"
	// ClientCertSubjectHeader holds the subject of the presented certificate.
	ClientCertSubjectHeader = "x-consul-client-cert-subject"
	// ClientCertSHA256Header holds the SHA-256 fingerprint of the presented
	// certificate.
	ClientCertSHA256Header = "x-consul-client-cert-sha256"

	ClientCertStatusVerified   = "verified"
	ClientCertStatusUnverified = "unverified"
	ClientCertStatusAbsent     = "absent"
)

// clientCertHeaders lists every header owned by the gateway. A sidecar removes
// all of them from callers that are not trusted gateways.
var clientCertHeaders = []string{
	ClientCertStatusHeader,
	ClientCertURISANHeader,
	ClientCertSubjectHeader,
	ClientCertSHA256Header,
}

// withoutClientCertHeaders removes the gateway-owned headers from every route
// on listeners that do not report client certificates (AllowValidOnly and
// listeners without frontend TLS validation).
//
// The gateway is the only hop that may write these headers, and a backend
// trusts a gateway as a whole, not per port. Without this, a client holding any
// valid certificate, or any client at all on a listener without validation,
// could send them and have them reach a backend that trusts this gateway.
// Only these headers are removed; TLS and routing behavior are unchanged.
func withoutClientCertHeaders(routes []*envoy_route_v3.Route) {
	for _, route := range routes {
		dropOwnedHeaderAdds(route)
		for _, h := range clientCertHeaders {
			route.RequestHeadersToRemove = appendUnique(route.RequestHeadersToRemove, h)
		}
	}
}

// dropOwnedHeaderAdds discards any addition of a gateway-owned header that came
// from the route definition, for example an HTTPRoute request header modifier.
//
// Envoy applies a route's removals before its additions, so the removal added by
// this package would not stop a route owner from setting one of these headers.
// Without this, a route owner could make the gateway report any client identity
// or verification status to a backend that trusts the gateway. The headers are
// reserved for the gateway; additions of them are ignored, not rejected.
func dropOwnedHeaderAdds(route *envoy_route_v3.Route) {
	kept := route.RequestHeadersToAdd[:0]
	for _, opt := range route.RequestHeadersToAdd {
		if !isClientCertHeader(opt.GetHeader().GetKey()) {
			kept = append(kept, opt)
		}
	}
	route.RequestHeadersToAdd = kept
}

func isClientCertHeader(name string) bool {
	for _, h := range clientCertHeaders {
		if strings.EqualFold(h, name) {
			return true
		}
	}
	return false
}

// withClientCertHeaders splits every route into three copies, in order, that
// match on the downstream TLS state:
//
//  1. tls_context.validated: the certificate chained to the trusted CA.
//  2. tls_context.presented: a certificate was sent but did not verify. Envoy
//     only reaches this with trust_chain_verification=ACCEPT_UNTRUSTED.
//  3. no certificate (the remaining traffic).
//
// Each copy removes all client-supplied headers owned by the gateway, then adds
// the ones that apply. Envoy runs a route's removals before its additions, and
// does not add a header whose formatted value is empty (for example a
// certificate without a URI SAN), so the explicit removal is what stops a forged
// header from surviving in that case.
//
// The copies of a route stay adjacent, so the original route precedence is
// unchanged. tls_context matching depends on session resumption being
// disabled, which applyAPIGatewayFrontendValidation does for this mode.
func withClientCertHeaders(routes []*envoy_route_v3.Route) []*envoy_route_v3.Route {
	out := make([]*envoy_route_v3.Route, 0, len(routes)*3)
	for _, route := range routes {
		out = append(out,
			clientCertRoute(route, ClientCertStatusVerified, true, boolTLSMatch(true, true)),
			clientCertRoute(route, ClientCertStatusUnverified, true, boolTLSMatch(true, false)),
			clientCertRoute(route, ClientCertStatusAbsent, false, boolTLSMatch(false, false)),
		)
	}
	return out
}

func boolTLSMatch(presented, validated bool) *envoy_route_v3.RouteMatch_TlsContextMatchOptions {
	return &envoy_route_v3.RouteMatch_TlsContextMatchOptions{
		Presented: wrapperspb.Bool(presented),
		Validated: wrapperspb.Bool(validated),
	}
}

func clientCertRoute(
	route *envoy_route_v3.Route,
	status string,
	withIdentity bool,
	tlsMatch *envoy_route_v3.RouteMatch_TlsContextMatchOptions,
) *envoy_route_v3.Route {
	r := proto.Clone(route).(*envoy_route_v3.Route)
	if r.Match == nil {
		r.Match = &envoy_route_v3.RouteMatch{}
	}
	r.Match.TlsContext = tlsMatch
	dropOwnedHeaderAdds(r)

	for _, h := range clientCertHeaders {
		r.RequestHeadersToRemove = appendUnique(r.RequestHeadersToRemove, h)
	}

	// Appended last so these win over any header modifier on the route.
	add := []*envoy_core_v3.HeaderValueOption{
		clientCertHeaderValue(ClientCertStatusHeader, status),
	}
	if withIdentity {
		add = append(add,
			clientCertHeaderValue(ClientCertURISANHeader, "%DOWNSTREAM_PEER_URI_SAN%"),
			clientCertHeaderValue(ClientCertSubjectHeader, "%DOWNSTREAM_PEER_SUBJECT%"),
			clientCertHeaderValue(ClientCertSHA256Header, "%DOWNSTREAM_PEER_FINGERPRINT_256%"),
		)
	}
	r.RequestHeadersToAdd = append(r.RequestHeadersToAdd, add...)
	return r
}

func clientCertHeaderValue(key, value string) *envoy_core_v3.HeaderValueOption {
	return &envoy_core_v3.HeaderValueOption{
		Header:       &envoy_core_v3.HeaderValue{Key: key, Value: value},
		AppendAction: envoy_core_v3.HeaderValueOption_OVERWRITE_IF_EXISTS_OR_ADD,
	}
}

func appendUnique(list []string, v string) []string {
	for _, existing := range list {
		if existing == v {
			return list
		}
	}
	return append(list, v)
}
