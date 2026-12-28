// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"fmt"
	"sort"

	xdscore "github.com/cncf/xds/go/xds/core/v3"
	xdsmatcher "github.com/cncf/xds/go/xds/type/matcher/v3"
	envoy_mutation_rules_v3 "github.com/envoyproxy/go-control-plane/envoy/config/common/mutation_rules/v3"
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_matching_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/common/matching/v3"
	envoy_skip_action_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/common/matcher/action/v3"
	envoy_http_header_mutation_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/http/header_mutation/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_ssl_inputs_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/matching/common_inputs/ssl/v3"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/proxycfg"
)

// makeClientCertHeaderGuardFilter builds the HTTP filter every HTTP sidecar
// puts on its public listener to protect the x-consul-client-cert-* headers.
//
// Those headers are written by API gateways. Any workload in the mesh can call
// a service and send the same names, and the sidecar sees only an mTLS peer, so
// it removes them from every request except the ones that come from a gateway
// the service lists as trusted in service-defaults. The peer is identified by
// the URI SAN of its mesh certificate, which a workload cannot choose.
//
// With no trusted gateway this is a plain header removal, so the default
// behaviour is that no caller can set these headers.
//
// The header removal is a header_mutation filter. For trusted gateways it is
// skipped with a match_delegate matcher on the downstream URI SAN, which keeps
// this to native Envoy features and needs no custom filter.
func makeClientCertHeaderGuardFilter(trustedSpiffeIDs []string) (*envoy_http_v3.HttpFilter, error) {
	mutations := &envoy_http_header_mutation_v3.HeaderMutation{
		Mutations: &envoy_http_header_mutation_v3.Mutations{},
	}
	for _, h := range clientCertHeaders {
		mutations.Mutations.RequestMutations = append(mutations.Mutations.RequestMutations,
			&envoy_mutation_rules_v3.HeaderMutation{
				Action: &envoy_mutation_rules_v3.HeaderMutation_Remove{Remove: h},
			})
	}

	if len(trustedSpiffeIDs) == 0 {
		return makeEnvoyHTTPFilter("envoy.filters.http.header_mutation", mutations)
	}

	mutationsAny, err := anypb.New(mutations)
	if err != nil {
		return nil, err
	}
	input, err := anypb.New(&envoy_ssl_inputs_v3.UriSanInput{})
	if err != nil {
		return nil, err
	}
	skip, err := anypb.New(&envoy_skip_action_v3.SkipFilter{})
	if err != nil {
		return nil, err
	}

	// Sorted so the generated config is stable across pushes.
	ids := append([]string(nil), trustedSpiffeIDs...)
	sort.Strings(ids)

	var predicates []*xdsmatcher.Matcher_MatcherList_Predicate
	for _, id := range ids {
		predicates = append(predicates, &xdsmatcher.Matcher_MatcherList_Predicate{
			MatchType: &xdsmatcher.Matcher_MatcherList_Predicate_SinglePredicate_{
				SinglePredicate: &xdsmatcher.Matcher_MatcherList_Predicate_SinglePredicate{
					Input: &xdscore.TypedExtensionConfig{
						Name:        "envoy.matching.inputs.uri_san",
						TypedConfig: input,
					},
					Matcher: &xdsmatcher.Matcher_MatcherList_Predicate_SinglePredicate_ValueMatch{
						ValueMatch: &xdsmatcher.StringMatcher{
							MatchPattern: &xdsmatcher.StringMatcher_Exact{Exact: id},
						},
					},
				},
			},
		})
	}

	predicate := predicates[0]
	if len(predicates) > 1 {
		predicate = &xdsmatcher.Matcher_MatcherList_Predicate{
			MatchType: &xdsmatcher.Matcher_MatcherList_Predicate_OrMatcher{
				OrMatcher: &xdsmatcher.Matcher_MatcherList_Predicate_PredicateList{Predicate: predicates},
			},
		}
	}

	cfg := &envoy_matching_v3.ExtensionWithMatcher{
		ExtensionConfig: &envoy_core_v3.TypedExtensionConfig{
			Name:        "envoy.filters.http.header_mutation",
			TypedConfig: mutationsAny,
		},
		XdsMatcher: &xdsmatcher.Matcher{
			MatcherType: &xdsmatcher.Matcher_MatcherList_{
				MatcherList: &xdsmatcher.Matcher_MatcherList{
					Matchers: []*xdsmatcher.Matcher_MatcherList_FieldMatcher{{
						Predicate: predicate,
						OnMatch: &xdsmatcher.Matcher_OnMatch{
							OnMatch: &xdsmatcher.Matcher_OnMatch_Action{
								Action: &xdscore.TypedExtensionConfig{
									Name:        "skip",
									TypedConfig: skip,
								},
							},
						},
					}},
				},
			},
		},
	}
	return makeEnvoyHTTPFilter("envoy.filters.http.match_delegate", cfg)
}

// trustedClientCertSourceSpiffeIDs returns the SPIFFE IDs of the API gateways
// the local service trusts, taken from its service-defaults.
//
// The gateway must be in this datacenter and trust domain. The ID is derived
// from the name, namespace and partition in service-defaults, not looked up
// from the catalog, so a workload cannot become trusted by registering itself:
// it would also need a Connect certificate for that exact service name, which
// service-registration ACLs control.
func trustedClientCertSourceSpiffeIDs(cfgSnap *proxycfg.ConfigSnapshot) ([]string, error) {
	cfg := cfgSnap.Proxy.ForwardedClientCert
	if cfg.IsZero() {
		return nil, nil
	}
	if cfgSnap.Roots == nil {
		return nil, fmt.Errorf("cannot trust gateways before the trust domain is known")
	}

	ids := make([]string, 0, len(cfg.TrustedSources))
	for _, src := range cfg.TrustedSources {
		id := connect.SpiffeIDService{
			Host:       cfgSnap.Roots.TrustDomain,
			Partition:  src.PartitionOrDefault(),
			Namespace:  src.NamespaceOrDefault(),
			Datacenter: cfgSnap.Datacenter,
			Service:    src.Name,
		}
		ids = append(ids, id.URI().String())
	}
	return ids, nil
}
