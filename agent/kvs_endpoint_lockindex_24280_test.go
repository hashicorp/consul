// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/testrpc"
)

// Regression test for https://github.com/hashicorp/consul/issues/24280.
func TestKVSEndpoint_PlainPutPreservesLockIndex_24280(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}
	t.Parallel()
	a := NewTestAgent(t, "")
	defer a.Shutdown()
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")

	put := func(path, body string) interface{} {
		t.Helper()
		req, _ := http.NewRequest("PUT", path, bytes.NewBufferString(body))
		obj, err := a.srv.KVSEndpoint(httptest.NewRecorder(), req)
		require.NoError(t, err)
		return obj
	}
	get := func() *structs.DirEntry {
		t.Helper()
		req, _ := http.NewRequest("GET", "/v1/kv/service/leader", nil)
		obj, err := a.srv.KVSEndpoint(httptest.NewRecorder(), req)
		require.NoError(t, err)
		return obj.(structs.DirEntries)[0]
	}

	id := makeTestSession(t, a.srv)

	require.Equal(t, true, put("/v1/kv/service/leader?acquire="+id, "node-a"))
	d := get()
	require.Equal(t, uint64(1), d.LockIndex)

	require.Equal(t, true, put("/v1/kv/service/leader", "node-a v2"))
	d = get()
	require.Equal(t, id, d.Session)
	require.Equal(t, "node-a v2", string(d.Value))
	require.Equal(t, uint64(1), d.LockIndex, "plain PUT must not reset LockIndex")

	require.Equal(t, true, put("/v1/kv/service/leader?release="+id, "node-a v2"))
	d = get()
	require.Empty(t, d.Session)
	require.Equal(t, uint64(1), d.LockIndex)

	require.Equal(t, true, put("/v1/kv/service/leader?acquire="+id, "node-a"))
	d = get()
	require.Equal(t, id, d.Session)
	require.Equal(t, uint64(2), d.LockIndex, "re-acquire must not reuse LockIndex 1")

	// CAS update while held must keep LockIndex.
	require.Equal(t, true, put("/v1/kv/service/leader?cas="+strconv.FormatUint(d.ModifyIndex, 10), "node-a cas"))
	d = get()
	require.Equal(t, "node-a cas", string(d.Value))
	require.Equal(t, uint64(2), d.LockIndex, "CAS must not reset LockIndex")
}
