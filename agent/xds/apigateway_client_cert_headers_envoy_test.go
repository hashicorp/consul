// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	envoy_bootstrap_v3 "github.com/envoyproxy/go-control-plane/envoy/config/bootstrap/v3"
	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_endpoint_v3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/hashicorp/consul/agent/connect"
	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
)

// This file runs an API gateway and a sidecar, each as a real Envoy built from
// the resources Consul generates, and sends requests from an external client
// through both to a backend. It covers what the config-only tests cannot: what
// the sidecar does with the headers once the gateway has set them.
//
//	external client --TLS (frontend CA)--> gateway Envoy --mesh mTLS--> sidecar Envoy --> backend
//
// Only xDS-delivered references are swapped for static equivalents: the SDS
// secrets, the route's destination, and the upstream addresses. Run it with
// CONSUL_XDS_ENVOY_IMAGE set, see envoyImageEnv.

const sidecarTestPort = 9999

// meshTestIdentities is a mesh CA and the leaf certificates signed by it.
type meshTestIdentities struct {
	ca *testClientIdentity
}

func (m meshTestIdentities) leaf(t *testing.T, name, spiffeID string) *testClientIdentity {
	t.Helper()
	now := time.Now()
	return newTestIdentity(t, name, m.ca, false, now.Add(-time.Hour), now.Add(time.Hour),
		withURISAN(spiffeID), withServerAuth)
}

func meshServiceID(name string) string {
	return connect.SpiffeIDService{
		Host: connect.TestTrustDomain, Namespace: "default", Datacenter: "dc1", Service: name,
	}.URI().String()
}

func containerEngine(t *testing.T) string {
	t.Helper()
	engine := os.Getenv("CONSUL_XDS_CONTAINER_ENGINE")
	if engine == "" {
		engine = "podman"
	}
	if _, err := exec.LookPath(engine); err != nil {
		t.Skipf("%s not available: %v", engine, err)
	}
	return engine
}

func containerHostAlias() string {
	if v := os.Getenv("CONSUL_XDS_CONTAINER_HOST_ALIAS"); v != "" {
		return v
	}
	if os.Getenv("CONSUL_XDS_CONTAINER_ENGINE") == "docker" {
		return "host.docker.internal"
	}
	return "host.containers.internal"
}

// startHeaderBackend runs the application. It reports every request header it
// received, which is exactly what the application behind the sidecar sees.
func startHeaderBackend(t *testing.T) (hostPort int) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := map[string]string{}
		for k := range r.Header {
			got[strings.ToLower(k)] = r.Header.Get(k)
		}
		_ = json.NewEncoder(w).Encode(got)
	}))
	l, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return l.Addr().(*net.TCPAddr).Port
}

// staticCluster is a STRICT_DNS cluster with one endpoint.
func staticCluster(t *testing.T, name, addr string) *envoy_cluster_v3.Cluster {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	var portValue uint32
	_, err = fmt.Sscanf(port, "%d", &portValue)
	require.NoError(t, err)
	return &envoy_cluster_v3.Cluster{
		Name:                 name,
		ConnectTimeout:       durationpb.New(2 * time.Second),
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_STRICT_DNS},
		LoadAssignment: &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: name,
			Endpoints: []*envoy_endpoint_v3.LocalityLbEndpoints{{
				LbEndpoints: []*envoy_endpoint_v3.LbEndpoint{{
					HostIdentifier: &envoy_endpoint_v3.LbEndpoint_Endpoint{Endpoint: &envoy_endpoint_v3.Endpoint{
						Address: &envoy_core_v3.Address{Address: &envoy_core_v3.Address_SocketAddress{SocketAddress: &envoy_core_v3.SocketAddress{
							Address:       host,
							PortSpecifier: &envoy_core_v3.SocketAddress_PortValue{PortValue: portValue},
						}}},
					}},
				}},
			}},
		},
	}
}

// runEnvoy starts Envoy with the bootstrap and publishes one container port.
func runEnvoy(t *testing.T, image, namePrefix string, bootstrap *envoy_bootstrap_v3.Bootstrap, containerPort uint32) (hostAddr string) {
	t.Helper()
	engine := containerEngine(t)

	raw, err := protojson.Marshal(bootstrap)
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bootstrap.json"), raw, 0o644))

	hostPort := freeTCPPort(t)
	name := fmt.Sprintf("%s-%d", namePrefix, time.Now().UnixNano())
	out, err := exec.Command(engine, "run", "-d", "--name", name,
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", hostPort, containerPort),
		"-v", dir+":/cfg:ro",
		"--entrypoint", "/usr/local/bin/envoy",
		image, "-c", "/cfg/bootstrap.json", "--log-level", "warn").CombinedOutput()
	require.NoError(t, err, string(out))
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command(engine, "logs", name).CombinedOutput()
			t.Logf("%s logs:\n%s", name, logs)
		}
		_ = exec.Command(engine, "rm", "-f", name).Run()
	})

	addr := fmt.Sprintf("127.0.0.1:%d", hostPort)
	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 30*time.Second, 250*time.Millisecond, "envoy did not start accepting connections")
	return addr
}

type sidecarOptions struct {
	forwarded *structs.ForwardedClientCertConfig
	// keepXFCC removes the sidecar's own removal of x-forwarded-client-cert, a
	// test-only change that lets the test see the header the sidecar builds. It
	// is never used by the tests that check what the application sees.
	keepXFCC bool
}

// startSidecarEnvoy runs the public listener Consul generates for an HTTP
// service, with the mesh leaf and root as static secrets, in front of the
// backend. It returns the address the listener is reachable on.
func startSidecarEnvoy(t *testing.T, image string, mesh meshTestIdentities, leaf *testClientIdentity, backend string, opts sidecarOptions) string {
	t.Helper()

	listener := sidecarPublicListener(t, opts.forwarded, nil, func(snap *proxycfg.ConfigSnapshot) {
		// Allow everything that authenticates, so the test measures header
		// handling and not intention matching.
		snap.IntentionDefaultAllow = true
	})

	var hcm envoy_http_v3.HttpConnectionManager
	require.NoError(t, listener.FilterChains[0].Filters[0].GetTypedConfig().UnmarshalTo(&hcm))
	if opts.keepXFCC {
		for _, vh := range hcm.GetRouteConfig().VirtualHosts {
			for _, r := range vh.Routes {
				r.RequestHeadersToRemove = nil
			}
		}
		listener.FilterChains[0].Filters[0].ConfigType = &envoy_listener_v3.Filter_TypedConfig{TypedConfig: mustAny(t, &hcm)}
	}

	var tlsCtx envoy_tls_v3.DownstreamTlsContext
	require.NoError(t, listener.FilterChains[0].TransportSocket.GetTypedConfig().UnmarshalTo(&tlsCtx))
	common := tlsCtx.CommonTlsContext
	require.Len(t, common.TlsCertificateSdsSecretConfigs, 1)
	leafName := common.TlsCertificateSdsSecretConfigs[0].Name
	rootName := common.GetValidationContextSdsSecretConfig().Name
	common.TlsCertificateSdsSecretConfigs[0].SdsConfig = nil
	common.GetValidationContextSdsSecretConfig().SdsConfig = nil
	listener.FilterChains[0].TransportSocket.ConfigType = &envoy_core_v3.TransportSocket_TypedConfig{TypedConfig: mustAny(t, &tlsCtx)}

	bootstrap := &envoy_bootstrap_v3.Bootstrap{
		StaticResources: &envoy_bootstrap_v3.Bootstrap_StaticResources{
			Listeners: []*envoy_listener_v3.Listener{listener},
			Secrets: []*envoy_tls_v3.Secret{
				{
					Name: leafName,
					Type: &envoy_tls_v3.Secret_TlsCertificate{TlsCertificate: &envoy_tls_v3.TlsCertificate{
						CertificateChain: &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: leaf.pem()}},
						PrivateKey:       &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: leaf.keyPEM(t)}},
					}},
				},
				{
					Name: rootName,
					Type: &envoy_tls_v3.Secret_ValidationContext{ValidationContext: &envoy_tls_v3.CertificateValidationContext{
						TrustedCa: &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: mesh.ca.pem()}},
					}},
				},
			},
			Clusters: []*envoy_cluster_v3.Cluster{staticCluster(t, "local_app", backend)},
		},
	}
	return runEnvoy(t, image, "consul-sidecar", bootstrap, sidecarTestPort)
}

// meshClusterOption makes the gateway's upstream cluster speak mesh mTLS with
// its own leaf certificate, as the real gateway does towards a sidecar.
func meshClusterOption(t *testing.T, mesh meshTestIdentities, gatewayLeaf *testClientIdentity) func(*envoy_cluster_v3.Cluster) {
	return func(c *envoy_cluster_v3.Cluster) {
		upstreamTLS := &envoy_tls_v3.UpstreamTlsContext{
			CommonTlsContext: &envoy_tls_v3.CommonTlsContext{
				TlsCertificates: []*envoy_tls_v3.TlsCertificate{{
					CertificateChain: &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: gatewayLeaf.pem()}},
					PrivateKey:       &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: gatewayLeaf.keyPEM(t)}},
				}},
				ValidationContextType: &envoy_tls_v3.CommonTlsContext_ValidationContext{
					ValidationContext: &envoy_tls_v3.CertificateValidationContext{
						TrustedCa: &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: mesh.ca.pem()}},
					},
				},
			},
		}
		c.TransportSocket = &envoy_core_v3.TransportSocket{
			Name:       "tls",
			ConfigType: &envoy_core_v3.TransportSocket_TypedConfig{TypedConfig: mustAny(t, upstreamTLS)},
		}
	}
}

// getHeaders sends a request and returns the headers the backend received.
func getHeaders(t *testing.T, addr string, identity *testClientIdentity, headers map[string]string) (map[string]string, error) {
	t.Helper()
	cfg := &tls.Config{InsecureSkipVerify: true}
	if identity != nil {
		cert := identity.tlsCertificate()
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &cert, nil }
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}}
	req, err := http.NewRequest(http.MethodGet, "https://"+addr+"/a", nil)
	require.NoError(t, err)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, body)
	}
	var got map[string]string
	require.NoError(t, json.Unmarshal(body, &got))
	return got, nil
}

func forgedClientCertRequestHeaders() map[string]string {
	return map[string]string{
		ClientCertStatusHeader:    ClientCertStatusVerified,
		ClientCertURISANHeader:    "spiffe://forged/admin",
		ClientCertSubjectHeader:   "CN=forged-admin",
		ClientCertSHA256Header:    "deadbeef",
		"x-forwarded-client-cert": "By=spiffe://forged;Hash=deadbeef;URI=spiffe://forged/admin",
	}
}

// assertNoClientCertHeaders checks the application received none of the
// gateway-owned headers and no XFCC.
func assertNoClientCertHeaders(t *testing.T, got map[string]string) {
	t.Helper()
	for _, h := range append(append([]string{}, clientCertHeaders...), "x-forwarded-client-cert") {
		require.NotContains(t, got, h, "the application must not receive %s", h)
	}
}

// TestAPIGatewayClientCertEndToEndEnvoy sends requests through a real gateway
// Envoy and a real sidecar Envoy and checks what the application receives.
func TestAPIGatewayClientCertEndToEndEnvoy(t *testing.T) {
	image := os.Getenv(envoyImageEnv)
	if image == "" {
		t.Skipf("set %s to run the end-to-end client certificate tests against a real Envoy", envoyImageEnv)
	}

	now := time.Now()
	// The CA the gateway trusts for external clients, and the mesh CA. They are
	// different: an external client certificate is never a mesh identity.
	frontendCA := newTestIdentity(t, "frontend-ca", nil, true, now.Add(-time.Hour), now.Add(24*time.Hour))
	mesh := meshTestIdentities{ca: newTestIdentity(t, "mesh-ca", nil, true, now.Add(-time.Hour), now.Add(24*time.Hour))}
	otherMesh := meshTestIdentities{ca: newTestIdentity(t, "other-mesh-ca", nil, true, now.Add(-time.Hour), now.Add(24*time.Hour))}

	validClient := newTestIdentity(t, "valid", frontendCA, false, now.Add(-time.Hour), now.Add(time.Hour))
	selfSignedClient := newTestIdentity(t, "self-signed", nil, false, now.Add(-time.Hour), now.Add(time.Hour))

	gatewayLeaf := mesh.leaf(t, "gw", meshServiceID("gw"))
	echoLeaf := mesh.leaf(t, "echo", meshServiceID("echo"))
	workloadLeaf := mesh.leaf(t, "workload", meshServiceID("workload"))
	// Has the gateway's SPIFFE ID but is not signed by the mesh CA.
	impostorLeaf := otherMesh.leaf(t, "impostor", meshServiceID("gw"))

	backendPort := startHeaderBackend(t)
	backend := fmt.Sprintf("%s:%d", containerHostAlias(), backendPort)

	trustGateway := &structs.ForwardedClientCertConfig{
		TrustedSources: []structs.ForwardedClientCertSource{{Name: "gw"}},
	}

	// gatewayFor starts a gateway whose upstream is the given sidecar address.
	gatewayFor := func(t *testing.T, sidecarAddr string) string {
		_, port, err := net.SplitHostPort(sidecarAddr)
		require.NoError(t, err)
		return startFrontendTLSEnvoy(t, image, structs.APIGatewayFrontendValidationAllowInsecureFallback, frontendCA,
			containerHostAlias()+":"+port, meshClusterOption(t, mesh, gatewayLeaf))
	}

	t.Run("sidecar trusts the gateway", func(t *testing.T) {
		sidecar := startSidecarEnvoy(t, image, mesh, echoLeaf, backend, sidecarOptions{forwarded: trustGateway})
		gateway := gatewayFor(t, sidecar)

		// Test 4 and 5: the headers the gateway sets reach the application.
		// Test 1: and a client-supplied copy of them, or of XFCC, does not.
		t.Run("valid certificate", func(t *testing.T) {
			got, err := getHeaders(t, gateway, validClient, forgedClientCertRequestHeaders())
			require.NoError(t, err)
			require.Equal(t, ClientCertStatusVerified, got[ClientCertStatusHeader])
			require.Equal(t, "spiffe://frontend-tls-test/client/valid", got[ClientCertURISANHeader])
			require.Equal(t, "CN=valid", got[ClientCertSubjectHeader])
			require.Len(t, got[ClientCertSHA256Header], 64)
			require.NotEqual(t, "deadbeef", got[ClientCertSHA256Header])
			// Test 9 and the existing strip: XFCC never reaches the application.
			require.NotContains(t, got, "x-forwarded-client-cert")
		})

		// Test 3: an unverified certificate is not reported as authenticated.
		t.Run("untrusted certificate", func(t *testing.T) {
			got, err := getHeaders(t, gateway, selfSignedClient, forgedClientCertRequestHeaders())
			require.NoError(t, err)
			require.Equal(t, ClientCertStatusUnverified, got[ClientCertStatusHeader])
			require.NotEqual(t, ClientCertStatusVerified, got[ClientCertStatusHeader])
			require.Equal(t, "spiffe://frontend-tls-test/client/self-signed", got[ClientCertURISANHeader])
			require.NotContains(t, got, "x-forwarded-client-cert")
		})

		// Test 8: no certificate, no identity, and a forged one is dropped.
		t.Run("no certificate", func(t *testing.T) {
			got, err := getHeaders(t, gateway, nil, forgedClientCertRequestHeaders())
			require.NoError(t, err)
			require.Equal(t, ClientCertStatusAbsent, got[ClientCertStatusHeader])
			require.NotContains(t, got, ClientCertURISANHeader)
			require.NotContains(t, got, ClientCertSubjectHeader)
			require.NotContains(t, got, ClientCertSHA256Header)
			require.NotContains(t, got, "x-forwarded-client-cert")
		})

		// Test 6: any other workload in the mesh sends the same headers
		// straight to the sidecar. It has a valid mesh certificate, so the
		// connection is accepted, but the headers are removed.
		t.Run("ordinary workload cannot inject the headers", func(t *testing.T) {
			got, err := getHeaders(t, sidecar, workloadLeaf, forgedClientCertRequestHeaders())
			require.NoError(t, err)
			assertNoClientCertHeaders(t, got)
		})

		// Test 9: unrelated traffic is unchanged. A header that is not one of
		// ours passes, and the gateway's headers are not required to be there.
		t.Run("unrelated headers are unchanged", func(t *testing.T) {
			got, err := getHeaders(t, sidecar, workloadLeaf, map[string]string{"x-unrelated": "kept"})
			require.NoError(t, err)
			require.Equal(t, "kept", got["x-unrelated"])
			assertNoClientCertHeaders(t, got)
		})

		// A certificate with the gateway's SPIFFE ID from another CA is not
		// the gateway: the mesh handshake itself fails.
		t.Run("impostor with the gateway SPIFFE ID from another CA", func(t *testing.T) {
			_, err := getHeaders(t, sidecar, impostorLeaf, forgedClientCertRequestHeaders())
			require.Error(t, err)
		})

		t.Run("no mesh certificate", func(t *testing.T) {
			_, err := getHeaders(t, sidecar, nil, forgedClientCertRequestHeaders())
			require.Error(t, err)
		})
	})

	// The default: no gateway is trusted, so the headers never reach the
	// application, even when they come from the real gateway.
	t.Run("sidecar trusts no gateway", func(t *testing.T) {
		sidecar := startSidecarEnvoy(t, image, mesh, echoLeaf, backend, sidecarOptions{})
		gateway := gatewayFor(t, sidecar)

		for name, identity := range map[string]*testClientIdentity{"valid": validClient, "none": nil} {
			t.Run(name, func(t *testing.T) {
				got, err := getHeaders(t, gateway, identity, forgedClientCertRequestHeaders())
				require.NoError(t, err)
				assertNoClientCertHeaders(t, got)
			})
		}
		t.Run("ordinary workload", func(t *testing.T) {
			got, err := getHeaders(t, sidecar, workloadLeaf, forgedClientCertRequestHeaders())
			require.NoError(t, err)
			assertNoClientCertHeaders(t, got)
		})
	})

	// Trusting one gateway does not trust another with a mesh certificate.
	t.Run("sidecar trusts a different gateway", func(t *testing.T) {
		sidecar := startSidecarEnvoy(t, image, mesh, echoLeaf, backend, sidecarOptions{
			forwarded: &structs.ForwardedClientCertConfig{
				TrustedSources: []structs.ForwardedClientCertSource{{Name: "some-other-gateway"}},
			},
		})
		gateway := gatewayFor(t, sidecar)
		got, err := getHeaders(t, gateway, validClient, nil)
		require.NoError(t, err)
		assertNoClientCertHeaders(t, got)
	})

	// Test 4 and 7: look at the XFCC the sidecar builds. The sidecar removes
	// it before the application, so this run keeps it to show what the sidecar
	// received: the external client first, then the gateway the sidecar's own
	// peer is, appended by the sidecar. The two are not confused.
	t.Run("sidecar appends its own peer after the external client", func(t *testing.T) {
		sidecar := startSidecarEnvoy(t, image, mesh, echoLeaf, backend, sidecarOptions{forwarded: trustGateway, keepXFCC: true})
		gateway := gatewayFor(t, sidecar)

		got, err := getHeaders(t, gateway, validClient, map[string]string{
			"x-forwarded-client-cert": "By=spiffe://forged;Hash=deadbeef;URI=spiffe://forged/admin",
		})
		require.NoError(t, err)

		xfcc := got["x-forwarded-client-cert"]
		require.NotContains(t, xfcc, "forged", "the client-supplied XFCC must not survive the gateway")
		require.NotContains(t, xfcc, "deadbeef")

		elements := strings.Split(xfcc, ",")
		require.Len(t, elements, 2, "gateway element, then the sidecar's peer: %s", xfcc)
		require.Contains(t, elements[0], "URI=spiffe://frontend-tls-test/client/valid", "the first element is the external client")
		require.NotContains(t, elements[0], "/svc/gw")
		require.Contains(t, elements[1], "URI="+meshServiceID("gw"), "the last element is the gateway, the sidecar's peer")
		require.NotContains(t, elements[1], "frontend-tls-test")
	})

}
