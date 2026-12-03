// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package httpapi

import (
	"bufio"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// rawGet writes a complete request to conn and reads the response.
func rawGet(t *testing.T, r *bufio.Reader, conn interface {
	Write([]byte) (int, error)
}, path string) *http.Response {
	t.Helper()
	_, err := conn.Write([]byte("GET " + path + " HTTP/1.1\r\nHost: consul\r\n\r\n"))
	require.NoError(t, err)
	resp, err := http.ReadResponse(r, nil)
	require.NoError(t, err)
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

// TestHTTPTimeouts_Defaults verifies the timeouts the HTTP server of an agent
// runs with when none are configured. The write timeout is long on purpose:
// blocking queries and streams are written to over their whole life.
func TestHTTPTimeouts_Defaults(t *testing.T) {
	e := newEnv(t, "")

	self, err := e.admin.Agent().Self()
	require.NoError(t, err)
	debug := self["DebugConfig"]

	require.Equal(t, (10 * time.Second).String(), debug["HTTPReadHeaderTimeout"])
	require.Equal(t, (15 * time.Minute).String(), debug["HTTPWriteTimeout"])
	require.Equal(t, (120 * time.Second).String(), debug["HTTPIdleTimeout"])
}

// TestHTTPTimeouts_Enforced verifies that the timeouts in http_config are
// enforced on the connections of the HTTP server.
func TestHTTPTimeouts_Enforced(t *testing.T) {
	e := newEnv(t, `http_config {
  read_header_timeout = "2s"
  idle_timeout = "10s"
  write_timeout = "4s"
}`)

	t.Run("a client that never finishes its request headers is disconnected", func(t *testing.T) {
		conn := dialTCP(t, e.httpAddr)
		_, err := conn.Write([]byte("GET /v1/status/leader HTTP/1.1\r\nHost: consul\r\n"))
		require.NoError(t, err)

		start := time.Now()
		require.NoError(t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))
		_, err = bufio.NewReader(conn).ReadByte()
		require.Error(t, err, "the server closes the connection instead of answering")
		require.NotContains(t, err.Error(), "timeout", "the client gave up first")

		waited := time.Since(start)
		require.GreaterOrEqual(t, waited, 1500*time.Millisecond)
		require.Less(t, waited, 8*time.Second)
	})

	t.Run("a client that sends its headers in time is served", func(t *testing.T) {
		conn := dialTCP(t, e.httpAddr)
		r := bufio.NewReader(conn)

		_, err := conn.Write([]byte("GET /v1/status/leader HTTP/1.1\r\n"))
		require.NoError(t, err)
		time.Sleep(500 * time.Millisecond)
		_, err = conn.Write([]byte("Host: consul\r\n\r\n"))
		require.NoError(t, err)

		resp, err := http.ReadResponse(r, nil)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("an idle connection is closed but one that is used stays open", func(t *testing.T) {
		busy := dialTCP(t, e.httpAddr)
		busyReader := bufio.NewReader(busy)
		idle := dialTCP(t, e.httpAddr)
		idleReader := bufio.NewReader(idle)

		require.Equal(t, http.StatusOK, rawGet(t, idleReader, idle, "/v1/status/leader").StatusCode)
		start := time.Now()

		for i := 0; i < 3; i++ {
			require.Equal(t, http.StatusOK, rawGet(t, busyReader, busy, "/v1/status/leader").StatusCode, "request %d", i)
			time.Sleep(4 * time.Second)
		}

		require.NoError(t, idle.SetReadDeadline(time.Now().Add(20*time.Second)))
		_, err := idleReader.ReadByte()
		require.ErrorIs(t, err, io.EOF, "the idle connection was closed by the server")
		require.GreaterOrEqual(t, time.Since(start), 9*time.Second)

		require.Equal(t, http.StatusOK, rawGet(t, busyReader, busy, "/v1/status/leader").StatusCode, "the busy connection is still open")
	})

	t.Run("requests that finish within the write timeout are unaffected", func(t *testing.T) {
		for _, p := range protocols {
			client, base := e.client(t, p)

			plain := do(client, base+"/v1/status/leader")
			require.NoError(t, plain.err, p.name)
			require.Equal(t, http.StatusOK, plain.status, p.name)

			first := do(client, base+"/v1/catalog/services")
			require.NoError(t, first.err, p.name)
			blocking := do(client, fmt.Sprintf("%s/v1/catalog/services?index=%d&wait=2s", base, first.index))
			require.NoError(t, blocking.err, p.name)
			require.Equal(t, http.StatusOK, blocking.status, p.name)
		}
	})

	// A blocking query is answered when its wait time is up, and the answer is
	// written under the write timeout like any other. If the wait is longer
	// than the timeout, the client does not get a response. This is why the
	// default write timeout is as long as it is, and why it should stay above
	// the longest wait time that watchers use.
	t.Run("a blocking query that waits longer than the write timeout gets no response", func(t *testing.T) {
		for _, p := range protocols {
			client, base := e.client(t, p)
			first := do(client, base+"/v1/catalog/services")
			require.NoError(t, first.err, p.name)

			res := do(client, fmt.Sprintf("%s/v1/catalog/services?index=%d&wait=8s", base, first.index))
			require.Error(t, res.err, "%s: status %d, body %q", p.name, res.status, res.body)
			if p.http2 {
				require.Less(t, res.duration, 7*time.Second, "an HTTP/2 stream is reset when the write timeout passes")
			}
		}
	})
}
