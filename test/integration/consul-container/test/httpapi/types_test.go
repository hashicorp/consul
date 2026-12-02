// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package httpapi

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil/retry"
	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
)

// serverCertName is the name in the server certificates of the test harness.
const serverCertName = "server.dc1.consul"

// env is a one server datacenter whose HTTP API is reachable in clear text and
// over TLS, the latter being what HTTP/2 needs.
type env struct {
	// httpAddr and httpsAddr are host:port pairs as seen by the test.
	httpAddr  string
	httpsAddr string
	// caPEM is the certificate authority of the HTTPS listener.
	caPEM string
	// admin is a client to the server.
	admin *api.Client
}

func eventually(t *testing.T, check func(r *retry.R)) {
	t.Helper()
	retry.RunWith(libcluster.LongFailer(), t, check)
}

// protocol is a way of talking to the server's HTTP API.
type protocol struct {
	name string
	// tls selects the HTTPS listener.
	tls bool
	// http2 asks for HTTP/2, which is only available over TLS.
	http2 bool
}

var protocols = []protocol{
	{name: "HTTP/1.1", tls: false},
	{name: "HTTP/1.1 over TLS", tls: true},
	{name: "HTTP/2 over TLS", tls: true, http2: true},
}

// client returns an HTTP client for p and the base URL it must use. The
// client keeps connections alive, so requests share a connection.
func (e *env) client(t *testing.T, p protocol) (*http.Client, string) {
	t.Helper()

	transport := &http.Transport{MaxIdleConnsPerHost: 4}
	base := "http://" + e.httpAddr
	if p.tls {
		roots := x509.NewCertPool()
		require.True(t, roots.AppendCertsFromPEM([]byte(e.caPEM)))
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: serverCertName, MinVersion: tls.VersionTLS12}
		transport.ForceAttemptHTTP2 = p.http2
		if !p.http2 {
			// A non-nil, empty map keeps the client from negotiating h2.
			transport.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
		}
		base = "https://" + e.httpsAddr
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 90 * time.Second}, base
}

// response is what a request to the API returned.
type response struct {
	status int
	// protoMajor is the HTTP version the response came over.
	protoMajor int
	header     http.Header
	body       string
	// index is the X-Consul-Index of the response, zero if it has none.
	index    uint64
	duration time.Duration
	err      error
}

// do makes a GET request and measures how long it took.
func do(c *http.Client, url string) response {
	start := time.Now()
	resp, err := c.Get(url)
	if err != nil {
		return response{err: err, duration: time.Since(start)}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	res := response{
		status:     resp.StatusCode,
		protoMajor: resp.ProtoMajor,
		header:     resp.Header,
		body:       string(body),
		duration:   time.Since(start),
		err:        err,
	}
	res.index, _ = strconv.ParseUint(resp.Header.Get("X-Consul-Index"), 10, 64)
	return res
}

// dialTCP opens a raw connection to addr.
func dialTCP(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}
