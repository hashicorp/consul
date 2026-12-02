// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package httpapi

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
)

// blockingEndpoint is an endpoint that supports blocking queries.
type blockingEndpoint struct {
	name string
	path string
	// change makes the data behind the endpoint change. It is nil for
	// endpoints that are hard to change from a test.
	change func(t *testing.T, c *api.Client)
}

var registrations atomic.Int64

func registerService(t *testing.T, c *api.Client, name string) {
	t.Helper()
	n := registrations.Add(1)
	_, err := c.Catalog().Register(&api.CatalogRegistration{
		Node:    fmt.Sprintf("blocking-node-%d", n),
		Address: "192.0.2.10",
		Service: &api.AgentService{ID: fmt.Sprintf("%s-%d", name, n), Service: name, Port: 80},
	}, nil)
	require.NoError(t, err)
}

var blockingEndpoints = []blockingEndpoint{
	{
		name: "KV",
		path: "/v1/kv/blocking-key",
		change: func(t *testing.T, c *api.Client) {
			_, err := c.KV().Put(&api.KVPair{Key: "blocking-key", Value: []byte(time.Now().String())}, nil)
			require.NoError(t, err)
		},
	},
	{
		name:   "catalog services",
		path:   "/v1/catalog/services",
		change: func(t *testing.T, c *api.Client) { registerService(t, c, "blocking-svc") },
	},
	{
		name:   "health of a service",
		path:   "/v1/health/service/blocking-web",
		change: func(t *testing.T, c *api.Client) { registerService(t, c, "blocking-web") },
	},
	{name: "Connect CA roots", path: "/v1/connect/ca/roots"},
	{name: "Connect CA roots through the agent", path: "/v1/agent/connect/ca/roots"},
}

// TestBlockingQueries verifies blocking queries on the endpoints that
// watchers are built on, over each way of talking to the API: a query for the
// current index waits for its time to run out, returning the same index, and
// wakes up as soon as the data changes.
func TestBlockingQueries(t *testing.T) {
	e := newEnv(t, "")

	_, err := e.admin.KV().Put(&api.KVPair{Key: "blocking-key", Value: []byte("initial")}, nil)
	require.NoError(t, err)
	registerService(t, e.admin, "blocking-web")

	for _, p := range protocols {
		t.Run(p.name, func(t *testing.T) {
			client, base := e.client(t, p)

			for _, ep := range blockingEndpoints {
				t.Run(ep.name, func(t *testing.T) {
					first := do(client, base+ep.path)
					require.NoError(t, first.err)
					require.Equal(t, http.StatusOK, first.status, first.body)
					require.NotZero(t, first.index, "a blocking endpoint reports an index")
					if p.http2 {
						require.Equal(t, 2, first.protoMajor, "the connection must really be HTTP/2")
					}

					t.Run("an unchanged index waits for the wait time", func(t *testing.T) {
						res := do(client, fmt.Sprintf("%s%s?index=%d&wait=2s", base, ep.path, first.index))
						require.NoError(t, res.err)
						require.Equal(t, http.StatusOK, res.status, res.body)
						require.Equal(t, first.index, res.index)
						require.GreaterOrEqual(t, res.duration, 1800*time.Millisecond, "returned before the wait time")
						require.Less(t, res.duration, 4*time.Second, "waited much longer than asked")
					})

					t.Run("a stale index returns at once", func(t *testing.T) {
						res := do(client, fmt.Sprintf("%s%s?index=1&wait=10s", base, ep.path))
						require.NoError(t, res.err)
						require.Equal(t, http.StatusOK, res.status, res.body)
						require.Less(t, res.duration, 2*time.Second)
					})

					if ep.change == nil {
						return
					}

					t.Run("a change wakes the query up", func(t *testing.T) {
						current := do(client, base+ep.path)
						require.NoError(t, current.err)

						go func() {
							time.Sleep(1500 * time.Millisecond)
							ep.change(t, e.admin)
						}()

						res := do(client, fmt.Sprintf("%s%s?index=%d&wait=20s", base, ep.path, current.index))
						require.NoError(t, res.err)
						require.Equal(t, http.StatusOK, res.status, res.body)
						require.Greater(t, res.index, current.index)
						require.GreaterOrEqual(t, res.duration, time.Second, "woke up before the change")
						require.Less(t, res.duration, 10*time.Second, "did not wake up on the change")
					})
				})
			}
		})
	}
}

// TestBlockingQueries_SharedConnection verifies that back-to-back blocking
// queries can share one connection, which is how watchers use the API.
func TestBlockingQueries_SharedConnection(t *testing.T) {
	e := newEnv(t, "")

	for _, p := range protocols {
		t.Run(p.name, func(t *testing.T) {
			client, base := e.client(t, p)

			first := do(client, base+"/v1/catalog/services")
			require.NoError(t, first.err)

			index := first.index
			start := time.Now()
			for i := 0; i < 4; i++ {
				res := do(client, fmt.Sprintf("%s/v1/catalog/services?index=%d&wait=2s", base, index))
				require.NoError(t, res.err, "query %d", i)
				require.Equal(t, http.StatusOK, res.status, "query %d", i)
				require.Equal(t, index, res.index, "query %d", i)
				index = res.index
			}
			require.GreaterOrEqual(t, time.Since(start), 7*time.Second, "each of the four queries waited about two seconds")
		})
	}
}

// TestBlockingQueries_MaxQueryTime verifies that max_query_time caps the wait
// time a client can ask for.
func TestBlockingQueries_MaxQueryTime(t *testing.T) {
	e := newEnv(t, `max_query_time = "3s"`)
	client, base := e.client(t, protocol{name: "HTTP/1.1"})

	first := do(client, base+"/v1/catalog/services")
	require.NoError(t, first.err)

	res := do(client, fmt.Sprintf("%s/v1/catalog/services?index=%d&wait=60s", base, first.index))
	require.NoError(t, res.err)
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.GreaterOrEqual(t, res.duration, 2800*time.Millisecond)
	require.Less(t, res.duration, 6*time.Second, "a wait of 60s is capped at max_query_time")

	res = do(client, fmt.Sprintf("%s/v1/catalog/services?index=%d&wait=1s", base, first.index))
	require.NoError(t, res.err)
	require.Less(t, res.duration, 2500*time.Millisecond, "a shorter wait is honoured")
}

// TestBlockingQueries_InvalidParameters verifies how bad query parameters are
// refused.
func TestBlockingQueries_InvalidParameters(t *testing.T) {
	e := newEnv(t, "")
	client, base := e.client(t, protocol{name: "HTTP/1.1"})

	for name, tc := range map[string]struct{ query, want string }{
		"a wait that is not a duration": {"index=1&wait=soon", "Invalid wait time"},
		"an index that is not a number": {"index=latest", "Invalid index"},
		"a negative index":              {"index=-1", "Invalid index"},
	} {
		res := do(client, base+"/v1/catalog/services?"+tc.query)
		require.NoError(t, res.err, name)
		require.Equal(t, http.StatusBadRequest, res.status, name)
		require.Contains(t, res.body, tc.want, name)
	}
}
