// Copyright IBM Corp. 2026
// SPDX-License-Identifier: BUSL-1.1

package xds

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	envoy_bootstrap_v3 "github.com/envoyproxy/go-control-plane/envoy/config/bootstrap/v3"
	envoy_cluster_v3 "github.com/envoyproxy/go-control-plane/envoy/config/cluster/v3"
	envoy_core_v3 "github.com/envoyproxy/go-control-plane/envoy/config/core/v3"
	envoy_endpoint_v3 "github.com/envoyproxy/go-control-plane/envoy/config/endpoint/v3"
	envoy_listener_v3 "github.com/envoyproxy/go-control-plane/envoy/config/listener/v3"
	envoy_route_v3 "github.com/envoyproxy/go-control-plane/envoy/config/route/v3"
	envoy_http_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/filters/network/http_connection_manager/v3"
	envoy_tls_v3 "github.com/envoyproxy/go-control-plane/envoy/extensions/transport_sockets/tls/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/hashicorp/consul/agent/proxycfg"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/envoyextensions/xdscommon"
	"github.com/hashicorp/consul/sdk/testutil"
)

// envoyImageEnv opts in to the tests in this file, which run the listener and
// route resources Consul generates in a real Envoy. For example:
//
//	CONSUL_XDS_ENVOY_IMAGE=docker.io/envoyproxy/envoy:v1.36.13 go test ./agent/xds -run TestAPIGatewayFrontendTLSEnvoy
//
// CONSUL_XDS_CONTAINER_ENGINE selects the container engine (default podman).
const envoyImageEnv = "CONSUL_XDS_ENVOY_IMAGE"

type testClientIdentity struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	der  []byte
}

// identityOption adjusts the certificate template before it is signed.
type identityOption func(*x509.Certificate)

// withoutURISAN builds a leaf certificate that has no URI SAN.
func withoutURISAN(c *x509.Certificate) { c.URIs = nil }

// withURISAN sets the URI SAN of a leaf certificate.
func withURISAN(uri string) identityOption {
	return func(c *x509.Certificate) {
		u, err := url.Parse(uri)
		if err != nil {
			panic(err)
		}
		c.URIs = []*url.URL{u}
	}
}

// withServerAuth lets a leaf certificate be used on the server side too, as a
// mesh leaf certificate is.
func withServerAuth(c *x509.Certificate) {
	c.ExtKeyUsage = append(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
}

func newTestIdentity(t *testing.T, cn string, parent *testClientIdentity, isCA bool, notBefore, notAfter time.Time, opts ...identityOption) *testClientIdentity {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	require.NoError(t, err)
	spiffe, err := url.Parse("spiffe://frontend-tls-test/client/" + cn)
	require.NoError(t, err)

	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		BasicConstraintsValid: true,
		IsCA:                  isCA,
		KeyUsage:              x509.KeyUsageDigitalSignature,
	}
	if isCA {
		template.KeyUsage |= x509.KeyUsageCertSign
	} else {
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		template.URIs = []*url.URL{spiffe}
	}
	for _, opt := range opts {
		opt(template)
	}
	signer, signerKey := template, key
	if parent != nil {
		signer, signerKey = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, template, signer, &key.PublicKey, signerKey)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return &testClientIdentity{cert: cert, key: key, der: der}
}

func (i *testClientIdentity) pem() string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: i.der}))
}

func (i *testClientIdentity) keyPEM(t *testing.T) string {
	t.Helper()
	der, err := x509.MarshalECPrivateKey(i.key)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

func (i *testClientIdentity) tlsCertificate() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{i.der}, PrivateKey: i.key}
}

// startFrontendTLSEnvoy runs the generated listener for the given validation
// mode in Envoy and returns the address it is reachable on. Everything Envoy
// executes for the downstream TLS context, the HTTP connection manager and the
// routes comes from the resource generator; only xDS-delivered references are
// swapped for static equivalents (the client CA secret, the route config and the
// upstream cluster).
//
// clusterOpts adjust the upstream cluster, for example to add the mesh mTLS
// transport socket a gateway uses towards a sidecar.
func startFrontendTLSEnvoy(t *testing.T, image string, mode structs.APIGatewayFrontendValidationMode, clientCA *testClientIdentity, upstream string, clusterOpts ...func(*envoy_cluster_v3.Cluster)) string {
	t.Helper()

	engine := os.Getenv("CONSUL_XDS_CONTAINER_ENGINE")
	if engine == "" {
		engine = "podman"
	}
	if _, err := exec.LookPath(engine); err != nil {
		t.Skipf("%s not available: %v", engine, err)
	}

	validation := frontendTLSTestValidation(mode)
	got := generateFrontendTLSRaw(t, frontendTLSTestSnapshot(t, validation))

	listener := got.listener
	listener.Address = &envoy_core_v3.Address{Address: &envoy_core_v3.Address_SocketAddress{SocketAddress: &envoy_core_v3.SocketAddress{
		Address:       "0.0.0.0",
		PortSpecifier: &envoy_core_v3.SocketAddress_PortValue{PortValue: frontendTLSTestPort},
	}}}

	var caSecretName string
	for _, chain := range listener.FilterChains {
		var tlsCtx envoy_tls_v3.DownstreamTlsContext
		require.NoError(t, chain.TransportSocket.GetTypedConfig().UnmarshalTo(&tlsCtx))
		var sds *envoy_tls_v3.SdsSecretConfig
		if combined := tlsCtx.CommonTlsContext.GetCombinedValidationContext(); combined != nil {
			sds = combined.GetValidationContextSdsSecretConfig()
		} else {
			sds = tlsCtx.CommonTlsContext.GetValidationContextSdsSecretConfig()
		}
		require.NotNil(t, sds)
		caSecretName = sds.Name
		sds.SdsConfig = nil // resolve against the static secret below
		chain.TransportSocket.ConfigType = &envoy_core_v3.TransportSocket_TypedConfig{TypedConfig: mustAny(t, &tlsCtx)}

		for _, filter := range chain.Filters {
			var hcm envoy_http_v3.HttpConnectionManager
			require.NoError(t, filter.GetTypedConfig().UnmarshalTo(&hcm))
			routeConfig := got.routes[hcm.GetRds().GetRouteConfigName()]
			require.NotNil(t, routeConfig)
			for _, vh := range routeConfig.VirtualHosts {
				vh.Domains = []string{"*"}
				for _, route := range vh.Routes {
					route.Action = &envoy_route_v3.Route_Route{Route: &envoy_route_v3.RouteAction{
						ClusterSpecifier: &envoy_route_v3.RouteAction_Cluster{Cluster: "echo"},
					}}
				}
				// Domains were collapsed to "*", so keep a single virtual host.
				routeConfig.VirtualHosts = []*envoy_route_v3.VirtualHost{vh}
				break
			}
			hcm.RouteSpecifier = &envoy_http_v3.HttpConnectionManager_RouteConfig{RouteConfig: routeConfig}
			filter.ConfigType = &envoy_listener_v3.Filter_TypedConfig{TypedConfig: mustAny(t, &hcm)}
		}
	}

	host, port, err := net.SplitHostPort(upstream)
	require.NoError(t, err)
	var portValue uint32
	_, err = fmt.Sscanf(port, "%d", &portValue)
	require.NoError(t, err)

	echoCluster := &envoy_cluster_v3.Cluster{
		Name:                 "echo",
		ConnectTimeout:       durationpb.New(2 * time.Second),
		ClusterDiscoveryType: &envoy_cluster_v3.Cluster_Type{Type: envoy_cluster_v3.Cluster_STRICT_DNS},
		LoadAssignment: &envoy_endpoint_v3.ClusterLoadAssignment{
			ClusterName: "echo",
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
	for _, opt := range clusterOpts {
		opt(echoCluster)
	}

	bootstrap := &envoy_bootstrap_v3.Bootstrap{
		StaticResources: &envoy_bootstrap_v3.Bootstrap_StaticResources{
			Listeners: []*envoy_listener_v3.Listener{listener},
			Secrets: []*envoy_tls_v3.Secret{{
				Name: caSecretName,
				Type: &envoy_tls_v3.Secret_ValidationContext{ValidationContext: &envoy_tls_v3.CertificateValidationContext{
					TrustedCa: &envoy_core_v3.DataSource{Specifier: &envoy_core_v3.DataSource_InlineString{InlineString: clientCA.pem()}},
				}},
			}},
			Clusters: []*envoy_cluster_v3.Cluster{echoCluster},
		},
	}
	raw, err := protojson.Marshal(bootstrap)
	require.NoError(t, err)

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "bootstrap.json"), raw, 0o644))

	hostPort := freeTCPPort(t)
	name := fmt.Sprintf("consul-frontend-tls-%d", time.Now().UnixNano())
	out, err := exec.Command(engine, "run", "-d", "--name", name,
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", hostPort, frontendTLSTestPort),
		"-v", dir+":/cfg:ro",
		"--entrypoint", "/usr/local/bin/envoy",
		image, "-c", "/cfg/bootstrap.json", "--log-level", "warn").CombinedOutput()
	require.NoError(t, err, string(out))
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command(engine, "logs", name).CombinedOutput()
			t.Logf("envoy logs:\n%s", logs)
		}
		_ = exec.Command(engine, "rm", "-f", name).Run()
	})

	addr := fmt.Sprintf("127.0.0.1:%d", hostPort)
	require.Eventually(t, func() bool {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: time.Second}, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 30*time.Second, 250*time.Millisecond, "envoy did not start accepting TLS connections")
	return addr
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func mustAny(t *testing.T, msg proto.Message) *anypb.Any {
	t.Helper()
	a, err := anypb.New(msg)
	require.NoError(t, err)
	return a
}

type rawGeneratedFrontendTLS struct {
	listener *envoy_listener_v3.Listener
	routes   map[string]*envoy_route_v3.RouteConfiguration
}

func generateFrontendTLSRaw(t *testing.T, snap *proxycfg.ConfigSnapshot) rawGeneratedFrontendTLS {
	t.Helper()

	resources, err := NewResourceGenerator(testutil.Logger(t), nil, true).AllResourcesFromSnapshot(snap)
	require.NoError(t, err)

	out := rawGeneratedFrontendTLS{routes: map[string]*envoy_route_v3.RouteConfiguration{}}
	for _, msg := range resources[xdscommon.ListenerType] {
		listener := msg.(*envoy_listener_v3.Listener)
		if listener.GetAddress().GetSocketAddress().GetPortValue() == frontendTLSTestPort {
			out.listener = listener
		}
	}
	for _, msg := range resources[xdscommon.RouteType] {
		route := msg.(*envoy_route_v3.RouteConfiguration)
		out.routes[route.Name] = route
	}
	require.NotNil(t, out.listener)
	return out
}

type frontendTLSEnvoyResponse struct {
	XFCC string `json:"xfcc"`
	// Headers the gateway owns, as the backend received them.
	Status  string `json:"status"`
	URISAN  string `json:"uriSan"`
	Subject string `json:"subject"`
	SHA256  string `json:"sha256"`
}

func TestAPIGatewayFrontendTLSEnvoy(t *testing.T) {
	image := os.Getenv(envoyImageEnv)
	if image == "" {
		t.Skipf("set %s to run the frontend TLS tests against a real Envoy", envoyImageEnv)
	}

	now := time.Now()
	trustedCA := newTestIdentity(t, "trusted-ca", nil, true, now.Add(-time.Hour), now.Add(24*time.Hour))
	otherCA := newTestIdentity(t, "other-ca", nil, true, now.Add(-time.Hour), now.Add(24*time.Hour))

	valid := newTestIdentity(t, "valid", trustedCA, false, now.Add(-time.Hour), now.Add(time.Hour))
	expired := newTestIdentity(t, "expired", trustedCA, false, now.Add(-3*time.Hour), now.Add(-time.Hour))
	untrusted := newTestIdentity(t, "untrusted", otherCA, false, now.Add(-time.Hour), now.Add(time.Hour))
	selfSigned := newTestIdentity(t, "self-signed", nil, false, now.Add(-time.Hour), now.Add(time.Hour))
	// A valid certificate without a URI SAN: Envoy does not set a header whose
	// formatted value is empty, so a forged one would survive unless the route
	// removes it first.
	noURISAN := newTestIdentity(t, "no-uri-san", trustedCA, false, now.Add(-time.Hour), now.Add(time.Hour), withoutURISAN)

	// The upstream reports the headers it received, which is what a backend sees.
	upstream := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(frontendTLSEnvoyResponse{
			XFCC:    r.Header.Get("X-Forwarded-Client-Cert"),
			Status:  r.Header.Get(ClientCertStatusHeader),
			URISAN:  r.Header.Get(ClientCertURISANHeader),
			Subject: r.Header.Get(ClientCertSubjectHeader),
			SHA256:  r.Header.Get(ClientCertSHA256Header),
		})
	}))
	l, err := net.Listen("tcp", "0.0.0.0:0")
	require.NoError(t, err)
	upstream.Listener = l
	upstream.Start()
	t.Cleanup(upstream.Close)

	hostAlias := os.Getenv("CONSUL_XDS_CONTAINER_HOST_ALIAS")
	if hostAlias == "" {
		hostAlias = "host.containers.internal"
		if os.Getenv("CONSUL_XDS_CONTAINER_ENGINE") == "docker" {
			hostAlias = "host.docker.internal"
		}
	}
	upstreamAddr := fmt.Sprintf("%s:%d", hostAlias, l.Addr().(*net.TCPAddr).Port)

	// A client-supplied XFCC that would impersonate another identity.
	const forged = "By=spiffe://forged;Hash=deadbeef;URI=spiffe://forged/admin"
	// Forged copies of every header the gateway owns, claiming a verified admin.
	forgedClientCertHeaders := map[string]string{
		ClientCertStatusHeader:  ClientCertStatusVerified,
		ClientCertURISANHeader:  "spiffe://forged/admin",
		ClientCertSubjectHeader: "CN=forged-admin",
		ClientCertSHA256Header:  "deadbeef",
	}

	do := func(t *testing.T, addr string, identity *testClientIdentity, withForged bool) (frontendTLSEnvoyResponse, error) {
		t.Helper()
		cfg := &tls.Config{InsecureSkipVerify: true}
		if identity != nil {
			// Always present the certificate. With Certificates, Go's client
			// silently omits one whose issuer is not in the server's
			// CertificateRequest CA list, which hides the untrusted cases.
			cert := identity.tlsCertificate()
			cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
				return &cert, nil
			}
		}
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: cfg, DisableKeepAlives: true}}
		req, err := http.NewRequest(http.MethodGet, "https://"+addr+"/a", nil)
		require.NoError(t, err)
		if withForged {
			req.Header.Set("X-Forwarded-Client-Cert", forged)
			for k, v := range forgedClientCertHeaders {
				req.Header.Set(k, v)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			return frontendTLSEnvoyResponse{}, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var out frontendTLSEnvoyResponse
		require.NoError(t, json.Unmarshal(body, &out))
		return out, nil
	}

	clients := []struct {
		name     string
		identity *testClientIdentity
		cn       string // expected identity in XFCC; empty when no certificate is presented
		verified bool
		status   string
	}{
		{"no certificate", nil, "", false, ClientCertStatusAbsent},
		{"valid certificate", valid, "valid", true, ClientCertStatusVerified},
		{"certificate from an untrusted CA", untrusted, "untrusted", false, ClientCertStatusUnverified},
		{"expired certificate", expired, "expired", false, ClientCertStatusUnverified},
		{"self-signed certificate", selfSigned, "self-signed", false, ClientCertStatusUnverified},
	}

	t.Run("AllowInsecureFallback", func(t *testing.T) {
		addr := startFrontendTLSEnvoy(t, image, structs.APIGatewayFrontendValidationAllowInsecureFallback, trustedCA, upstreamAddr)
		for _, tc := range clients {
			for _, withForged := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/forged XFCC=%v", tc.name, withForged), func(t *testing.T) {
					got, err := do(t, addr, tc.identity, withForged)
					// The handshake and the request succeed for every client.
					require.NoError(t, err)

					// A client-supplied XFCC is always dropped, never preserved
					// or appended to.
					require.NotContains(t, got.XFCC, "forged")
					require.NotContains(t, got.XFCC, "deadbeef")

					// The status is decided by the gateway from the TLS handshake
					// alone. A forged "verified" never survives, and only a
					// certificate that chained to the CA is reported as verified.
					require.Equal(t, tc.status, got.Status)
					require.NotContains(t, []string{got.URISAN, got.Subject, got.SHA256},
						"spiffe://forged/admin")
					require.NotEqual(t, "deadbeef", got.SHA256)
					require.NotEqual(t, "CN=forged-admin", got.Subject)

					if tc.identity == nil {
						// Nothing was presented, so there is nothing to forward and
						// no identity header, not even a forged one.
						require.Empty(t, got.XFCC)
						require.Empty(t, got.URISAN)
						require.Empty(t, got.Subject)
						require.Empty(t, got.SHA256)
						return
					}
					require.Equal(t, "spiffe://frontend-tls-test/client/"+tc.cn, got.URISAN)
					require.Equal(t, "CN="+tc.cn, got.Subject)
					require.Len(t, got.SHA256, 64)
					// Any presented certificate is forwarded, verified or not,
					// so the backend can make its own authorization decision.
					require.Contains(t, got.XFCC, "URI=spiffe://frontend-tls-test/client/"+tc.cn)
					require.Contains(t, got.XFCC, fmt.Sprintf(`Subject="CN=%s"`, tc.cn))
					require.Contains(t, got.XFCC, "Cert=")
				})
			}
		}
	})

	t.Run("AllowInsecureFallback certificate without a URI SAN", func(t *testing.T) {
		addr := startFrontendTLSEnvoy(t, image, structs.APIGatewayFrontendValidationAllowInsecureFallback, trustedCA, upstreamAddr)
		got, err := do(t, addr, noURISAN, true)
		require.NoError(t, err)
		require.Equal(t, ClientCertStatusVerified, got.Status)
		// Nothing to report, and the forged value must not survive in its place.
		require.Empty(t, got.URISAN)
		require.Equal(t, "CN=no-uri-san", got.Subject)
		require.Len(t, got.SHA256, 64)
	})

	// AllowValidOnly is unchanged: only a valid certificate gets through, and
	// no client identity is forwarded.
	t.Run("AllowValidOnly", func(t *testing.T) {
		addr := startFrontendTLSEnvoy(t, image, structs.APIGatewayFrontendValidationAllowValidOnly, trustedCA, upstreamAddr)
		for _, tc := range clients {
			t.Run(tc.name, func(t *testing.T) {
				got, err := do(t, addr, tc.identity, true)
				if !tc.verified {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				require.Empty(t, got.XFCC)
				// AllowValidOnly never reports a certificate, and a client with a
				// valid certificate cannot inject the gateway's headers either.
				require.Empty(t, got.Status)
				require.Empty(t, got.URISAN)
				require.Empty(t, got.Subject)
				require.Empty(t, got.SHA256)
			})
		}
	})
}
