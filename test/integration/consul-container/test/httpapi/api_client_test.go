// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package httpapi

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
)

// TestAPIClient_BlockingQueries verifies that the Go client's WaitIndex and
// WaitTime options, and the LastIndex it reports, follow the server's blocking
// query semantics.
func TestAPIClient_BlockingQueries(t *testing.T) {
	e := newEnv(t, "")
	c := e.admin

	_, meta, err := c.Catalog().Services(nil)
	require.NoError(t, err)
	require.NotZero(t, meta.LastIndex)

	t.Run("a query for the current index waits and reports the same index", func(t *testing.T) {
		start := time.Now()
		_, unchanged, err := c.Catalog().Services(&api.QueryOptions{WaitIndex: meta.LastIndex, WaitTime: 2 * time.Second})
		require.NoError(t, err)

		require.Equal(t, meta.LastIndex, unchanged.LastIndex)
		require.GreaterOrEqual(t, time.Since(start), 1800*time.Millisecond)
		require.Less(t, time.Since(start), 4*time.Second)
		require.GreaterOrEqual(t, unchanged.RequestTime, 1800*time.Millisecond)
	})

	t.Run("a change returns the query with a higher index and the new data", func(t *testing.T) {
		go func() {
			time.Sleep(time.Second)
			registerService(t, c, "client-watched")
		}()

		start := time.Now()
		services, changed, err := c.Catalog().Services(&api.QueryOptions{WaitIndex: meta.LastIndex, WaitTime: 20 * time.Second})
		require.NoError(t, err)

		require.Greater(t, changed.LastIndex, meta.LastIndex)
		require.Less(t, time.Since(start), 10*time.Second)
		require.Contains(t, services, "client-watched")
	})

	t.Run("an index of zero never blocks", func(t *testing.T) {
		start := time.Now()
		_, _, err := c.Catalog().Services(&api.QueryOptions{WaitIndex: 0, WaitTime: 10 * time.Second})
		require.NoError(t, err)
		require.Less(t, time.Since(start), 2*time.Second)
	})
}

// TestAPIClient_Consistency verifies the consistency modes of the Go client and
// the metadata of the responses that describe them.
func TestAPIClient_Consistency(t *testing.T) {
	e := newEnv(t, "")
	c := e.admin

	t.Run("the default mode is answered by the leader", func(t *testing.T) {
		_, meta, err := c.Catalog().Services(nil)
		require.NoError(t, err)

		require.True(t, meta.KnownLeader)
		require.Zero(t, meta.LastContact, "the leader is in contact with itself")
		require.Equal(t, "blocking-query", meta.QueryBackend)
		require.Equal(t, "allow", meta.DefaultACLPolicy)
		require.False(t, meta.CacheHit)
	})

	t.Run("stale and consistent reads are both served", func(t *testing.T) {
		_, stale, err := c.Catalog().Services(&api.QueryOptions{AllowStale: true})
		require.NoError(t, err)
		require.True(t, stale.KnownLeader)

		_, consistent, err := c.Catalog().Services(&api.QueryOptions{RequireConsistent: true})
		require.NoError(t, err)
		require.True(t, consistent.KnownLeader)
	})

	t.Run("stale and consistent together are refused", func(t *testing.T) {
		_, _, err := c.Catalog().Services(&api.QueryOptions{AllowStale: true, RequireConsistent: true})

		var statusErr api.StatusError
		require.True(t, errors.As(err, &statusErr), "%v", err)
		require.Equal(t, http.StatusBadRequest, statusErr.Code)
		require.Contains(t, statusErr.Body, "Cannot specify ?stale with ?consistent")
	})

	t.Run("the response headers name the mode that was used", func(t *testing.T) {
		client, base := e.client(t, protocol{name: "HTTP/1.1"})
		for query, want := range map[string]string{
			"":            "leader",
			"?stale":      "stale",
			"?consistent": "consistent",
		} {
			res := do(client, base+"/v1/catalog/services"+query)
			require.NoError(t, res.err)
			require.Equal(t, want, res.header.Get("X-Consul-Effective-Consistency"), "query %q", query)
			require.Equal(t, "true", res.header.Get("X-Consul-Knownleader"), "query %q", query)
			require.NotEmpty(t, res.header.Get("X-Consul-Lastcontact"), "query %q", query)
		}
	})
}

// TestAPIClient_AgentCache verifies the client's cache option: the first
// cached query misses, later ones hit, and queries that do not ask for the
// cache never report a hit.
func TestAPIClient_AgentCache(t *testing.T) {
	e := newEnv(t, "")
	c := e.admin

	_, first, err := c.Catalog().Services(&api.QueryOptions{UseCache: true})
	require.NoError(t, err)
	require.False(t, first.CacheHit)

	_, second, err := c.Catalog().Services(&api.QueryOptions{UseCache: true})
	require.NoError(t, err)
	require.True(t, second.CacheHit)
	require.GreaterOrEqual(t, second.CacheAge, time.Duration(0))

	_, uncached, err := c.Catalog().Services(nil)
	require.NoError(t, err)
	require.False(t, uncached.CacheHit)
}

// TestAPIClient_ErrorMapping verifies how the Go client reports the errors of
// the API: the status code and message of a refused request, and which
// "not found" answers are mapped to empty results instead of errors.
func TestAPIClient_ErrorMapping(t *testing.T) {
	e := newEnv(t, "")
	c := e.admin

	t.Run("refused requests carry the status and the message", func(t *testing.T) {
		_, _, err := c.Catalog().Service("consul", "", &api.QueryOptions{Filter: "Service =="})
		requireStatus(t, err, http.StatusInternalServerError, "Failed to create boolean expression evaluator")

		_, _, err = c.Catalog().Services(&api.QueryOptions{Datacenter: "no-such-dc"})
		requireStatus(t, err, http.StatusInternalServerError, "No path to datacenter")

		_, _, err = c.ConfigEntries().Get(api.ServiceDefaults, "ghost", nil)
		requireStatus(t, err, http.StatusNotFound, `Config entry not found for "service-defaults" / "ghost"`)

		_, err = c.Raw().Write("/v1/status/leader", nil, nil, nil)
		requireStatus(t, err, http.StatusMethodNotAllowed, "not allowed")
	})

	t.Run("missing KV keys and sessions are empty results, not errors", func(t *testing.T) {
		pair, meta, err := c.KV().Get("does-not-exist", nil)
		require.NoError(t, err)
		require.Nil(t, pair)
		require.NotZero(t, meta.LastIndex, "a missing key still reports an index to block on")

		keys, _, err := c.KV().Keys("does-not-exist/", "/", nil)
		require.NoError(t, err)
		require.Empty(t, keys)

		session, _, err := c.Session().Info("00000000-0000-0000-0000-000000000000", nil)
		require.NoError(t, err)
		require.Nil(t, session)

		instances, _, err := c.Catalog().Service("no-such-service", "", nil)
		require.NoError(t, err)
		require.Empty(t, instances)
	})

	t.Run("a failed check-and-set is a result, not an error", func(t *testing.T) {
		ok, _, err := c.KV().CAS(&api.KVPair{Key: "cas-key", Value: []byte("x"), ModifyIndex: 999999}, nil)
		require.NoError(t, err)
		require.False(t, ok)
	})
}

func requireStatus(t *testing.T, err error, code int, message string) {
	t.Helper()
	var statusErr api.StatusError
	require.True(t, errors.As(err, &statusErr), "not a StatusError: %v", err)
	require.Equal(t, code, statusErr.Code)
	require.Contains(t, statusErr.Body, message)
}
