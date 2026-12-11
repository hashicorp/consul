// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"

	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"google.golang.org/protobuf/proto"

	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/lib"
)

// secretsFromSnapshot returns the xDS API representation of the "secrets"
// in the snapshot
func (s *ResourceGenerator) secretsFromSnapshot(cfgSnap *proxycfg.ConfigSnapshot) ([]proto.Message, error) {
	if cfgSnap == nil {
		return nil, errors.New("nil config given")
	}

	switch cfgSnap.Kind {
	case structs.ServiceKindAPIGateway:
		return s.secretsFromSnapshotAPIGateway(cfgSnap), nil
		// return any attached certs case :
	case structs.ServiceKindTerminatingGateway:
		return s.secretsFromSnapshotTerminatingGateway(cfgSnap), nil
	case structs.ServiceKindConnectProxy,
		structs.ServiceKindMeshGateway:
		return s.secretsFromSnapshotConnectProxy(cfgSnap), nil
	case structs.ServiceKindIngressGateway:
		return nil, nil
	default:
		return nil, fmt.Errorf("Invalid service kind: %v", cfgSnap.Kind)
	}
}

const (
	connectLeafSecretName = "connect-leaf"
	connectRootSecretName = "connect-root"
)

// secretsFromSnapshotConnectProxy returns the leaf certificate and CA root
// secrets that the public listener's TLS context refers to by name.
//
// Each secret is emitted on its own guard rather than as an all-or-nothing
// pair, matching the terminating gateway behaviour where a CA-only service
// yields a validation context with no tls_certificate. The two halves have
// genuinely independent lifetimes: a mesh gateway with no exported services
// holds valid CA roots but has its leaf watch cancelled and Leaf set to nil
// (see agent/proxycfg/mesh_gateway.go), and during a CA rotation the new roots
// must reach Envoy even if the re-signed leaf has not landed in the snapshot
// yet, otherwise inbound connections presenting a cert from the new CA fail
// validation.
//
// The guards themselves are still required: reading the leaf when it is nil
// would panic, and a validation context whose trusted CA is an empty string is
// rejected by Envoy.
//
// Note that the public listener is generated regardless of what is emitted
// here, because it only ever refers to these secrets by name. That asymmetry
// is deliberate:
//
//   - During a transient gap the listener stays byte-identical, so its filter
//     chain hash does not change, Envoy keeps serving with the secrets it
//     already holds, and no connections are drained. Gating the listener on
//     material readiness instead would rewrite the listener and drain every
//     established connection, which is the exact failure this SDS change
//     exists to remove.
//
//   - On a cold start the secrets never arrive, so the listener stays in
//     warming and never accepts traffic. That fails closed, which is the
//     correct outcome when there is no material to authenticate peers with.
func (s *ResourceGenerator) secretsFromSnapshotConnectProxy(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var resources []proto.Message

	if leaf := cfgSnap.Leaf(); leaf != nil {
		resources = append(resources, &envoy_tls_v3.Secret{
			Name: connectLeafSecretName,
			Type: &envoy_tls_v3.Secret_TlsCertificate{
				TlsCertificate: &envoy_tls_v3.TlsCertificate{
					CertificateChain: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_InlineString{
							InlineString: lib.EnsureTrailingNewline(leaf.CertPEM),
						},
					},
					PrivateKey: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_InlineString{
							InlineString: lib.EnsureTrailingNewline(leaf.PrivateKeyPEM),
						},
					},
				},
			},
		})
	}

	if rootPEMs := cfgSnap.RootPEMs(); rootPEMs != "" {
		resources = append(resources, &envoy_tls_v3.Secret{
			Name: connectRootSecretName,
			Type: &envoy_tls_v3.Secret_ValidationContext{
				ValidationContext: &envoy_tls_v3.CertificateValidationContext{
					TrustedCa: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_InlineString{
							InlineString: rootPEMs,
						},
					},
				},
			},
		})
	}

	return resources
}

// secretsFromSnapshotAPIGateway returns the "secrets" for an api-gateway service
func (s *ResourceGenerator) secretsFromSnapshotAPIGateway(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var resources []proto.Message

	cfgSnap.APIGateway.FileSystemCertificates.ForEachKey(func(ref structs.ResourceReference) bool {
		cert, ok := cfgSnap.APIGateway.FileSystemCertificates.Get(ref)
		if !ok || cert == nil {
			return true
		}
		resources = append(resources, &envoy_tls_v3.Secret{
			Name: ref.Name,
			Type: &envoy_tls_v3.Secret_TlsCertificate{
				TlsCertificate: &envoy_tls_v3.TlsCertificate{
					CertificateChain: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_Filename{
							Filename: cert.Certificate,
						}},
					PrivateKey: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_Filename{
							Filename: cert.PrivateKey,
						},
					},
				},
			},
		})
		return true
	})

	return resources
}

// terminatingGatewayLeafSecretName returns the SDS name for a linked service's
// Connect leaf certificate.
//
// Terminating gateways hold a separate leaf per linked service, so unlike a
// connect proxy the leaf name has to be per-service. ServiceName.String()
// is used rather than the bare name so that services with the same name in
// different namespaces or partitions cannot collide. The "-connect-leaf"
// suffix keeps these distinct from the "-cert"/"-ca" secrets, which carry the
// operator-supplied files used for the gateway's *upstream* connections.
func terminatingGatewayLeafSecretName(sn structs.ServiceName) string {
	return sn.String() + "-connect-leaf"
}

func (s *ResourceGenerator) secretsFromSnapshotTerminatingGateway(cfgSnap *proxycfg.ConfigSnapshot) []proto.Message {
	var resources []proto.Message

	// Downstream mTLS material for the gateway's own public listener. These are
	// Connect leaves on an automatic rotation timer, so they are delivered as
	// SDS secrets to keep the listener bytes stable across a rotation.
	//
	// ValidServices and ValidDestinations both skip services without a leaf, so
	// this emits secrets for exactly the services that get a filter chain.
	seen := make(map[structs.ServiceName]struct{})
	for _, svc := range append(cfgSnap.TerminatingGateway.ValidServices(), cfgSnap.TerminatingGateway.ValidDestinations()...) {
		if _, ok := seen[svc]; ok {
			continue
		}
		seen[svc] = struct{}{}

		leaf := cfgSnap.TerminatingGateway.ServiceLeaves[svc]
		if leaf == nil {
			continue
		}
		resources = append(resources, &envoy_tls_v3.Secret{
			Name: terminatingGatewayLeafSecretName(svc),
			Type: &envoy_tls_v3.Secret_TlsCertificate{
				TlsCertificate: &envoy_tls_v3.TlsCertificate{
					CertificateChain: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_InlineString{
							InlineString: lib.EnsureTrailingNewline(leaf.CertPEM),
						},
					},
					PrivateKey: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_InlineString{
							InlineString: lib.EnsureTrailingNewline(leaf.PrivateKeyPEM),
						},
					},
				},
			},
		})
	}

	// The CA roots are common to every filter chain, so a single shared secret
	// backs them all.
	if rootPEMs := cfgSnap.RootPEMs(); rootPEMs != "" && len(seen) > 0 {
		resources = append(resources, &envoy_tls_v3.Secret{
			Name: connectRootSecretName,
			Type: &envoy_tls_v3.Secret_ValidationContext{
				ValidationContext: &envoy_tls_v3.CertificateValidationContext{
					TrustedCa: &envoy_core_v3.DataSource{
						Specifier: &envoy_core_v3.DataSource_InlineString{
							InlineString: rootPEMs,
						},
					},
				},
			},
		})
	}

	// Upstream TLS material that the operator supplied as files (CAFile,
	// CertFile/KeyFile on the terminating-gateway config entry). The secrets
	// are keyed by file path, not by service, so services that share the same
	// files share one secret. Envoy creates one SDS subscription per secret
	// name, and each file-backed subscription takes its own inotify instance
	// (fs.inotify.max_user_instances, 128 by default). Keying by service made a
	// gateway with many linked services that share one CA bundle hit that
	// limit and abort on startup.
	emitted := make(map[string]struct{})
	emit := func(name string, secret *envoy_tls_v3.Secret) {
		if _, ok := emitted[name]; ok {
			return
		}
		emitted[name] = struct{}{}
		resources = append(resources, secret)
	}
	for _, services := range []map[structs.ServiceName]structs.GatewayService{
		cfgSnap.TerminatingGateway.GatewayServices,
		cfgSnap.TerminatingGateway.DestinationServices,
	} {
		for _, svc := range sortedServiceNames(services) {
			detail := services[svc]
			if detail.CertFile != "" && detail.KeyFile != "" {
				name := terminatingGatewayUpstreamCertSecretName(detail.CertFile, detail.KeyFile)
				emit(name, &envoy_tls_v3.Secret{
					Name: name,
					Type: &envoy_tls_v3.Secret_TlsCertificate{
						TlsCertificate: &envoy_tls_v3.TlsCertificate{
							CertificateChain: &envoy_core_v3.DataSource{
								Specifier: &envoy_core_v3.DataSource_Filename{Filename: detail.CertFile},
							},
							PrivateKey: &envoy_core_v3.DataSource{
								Specifier: &envoy_core_v3.DataSource_Filename{Filename: detail.KeyFile},
							},
						},
					},
				})
			}
			if detail.CAFile != "" {
				name := terminatingGatewayUpstreamCASecretName(detail.CAFile)
				emit(name, &envoy_tls_v3.Secret{
					Name: name,
					Type: &envoy_tls_v3.Secret_ValidationContext{
						ValidationContext: &envoy_tls_v3.CertificateValidationContext{
							TrustedCa: &envoy_core_v3.DataSource{
								Specifier: &envoy_core_v3.DataSource_Filename{Filename: detail.CAFile},
							},
						},
					},
				})
			}
		}
	}

	return resources
}

// terminatingGatewayUpstreamCASecretName returns the SDS secret name for an
// operator-supplied upstream CA file. Services that use the same file get the
// same name, so Envoy keeps one subscription and one file watcher for it.
func terminatingGatewayUpstreamCASecretName(caFile string) string {
	return "tgw-upstream-ca:" + fileSecretHash(caFile)
}

// terminatingGatewayUpstreamCertSecretName returns the SDS secret name for an
// operator-supplied upstream client certificate and key pair.
func terminatingGatewayUpstreamCertSecretName(certFile, keyFile string) string {
	return "tgw-upstream-cert:" + fileSecretHash(certFile, keyFile)
}

func fileSecretHash(paths ...string) string {
	h := sha256.New()
	for _, p := range paths {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func sortedServiceNames(m map[structs.ServiceName]structs.GatewayService) []structs.ServiceName {
	out := make([]structs.ServiceName, 0, len(m))
	for sn := range m {
		out = append(out, sn)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}
