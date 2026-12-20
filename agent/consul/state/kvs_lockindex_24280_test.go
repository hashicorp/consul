// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package state

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/structs"
	"github.com/hashicorp/consul/api"
)

// Regression tests for https://github.com/hashicorp/consul/issues/24280:
// a plain set (or CAS) of a key must not change its LockIndex, so that the
// (Key, LockIndex, Session) sequencer stays unique across acquisitions.

func kvs24280Entry(t *testing.T, s *Store, key string) *structs.DirEntry {
	t.Helper()
	_, e, err := s.KVSGet(nil, key, nil)
	require.NoError(t, err)
	require.NotNil(t, e)
	return e
}

func TestStateStore_KVSSet_PreservesLockIndex_24280(t *testing.T) {
	s := testStateStore(t)

	testRegisterNode(t, s, 1, "node1")
	session := testUUID()
	require.NoError(t, s.SessionCreate(2, &structs.Session{ID: session, Node: "node1"}))

	// Acquire: LockIndex becomes 1.
	ok, err := s.KVSLock(3, &structs.DirEntry{Key: "foo", Value: []byte("node-a"), Session: session})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, uint64(1), kvs24280Entry(t, s, "foo").LockIndex)

	// Plain set while held: Session stays, LockIndex must stay 1.
	require.NoError(t, s.KVSSet(4, &structs.DirEntry{Key: "foo", Value: []byte("node-a v2")}))
	e := kvs24280Entry(t, s, "foo")
	require.Equal(t, session, e.Session)
	require.Equal(t, "node-a v2", string(e.Value))
	require.Equal(t, uint64(4), e.ModifyIndex)
	require.Equal(t, uint64(1), e.LockIndex, "plain set must not reset LockIndex")

	// CAS while held: LockIndex must stay 1.
	ok, err = s.KVSSetCAS(5, &structs.DirEntry{Key: "foo", Value: []byte("node-a v3"),
		RaftIndex: structs.RaftIndex{ModifyIndex: e.ModifyIndex}})
	require.NoError(t, err)
	require.True(t, ok)
	e = kvs24280Entry(t, s, "foo")
	require.Equal(t, session, e.Session)
	require.Equal(t, uint64(1), e.LockIndex, "CAS must not reset LockIndex")

	// Transaction set and CAS while held: LockIndex must stay 1.
	_, errs := s.TxnRW(6, structs.TxnOps{{KV: &structs.TxnKVOp{Verb: api.KVSet,
		DirEnt: structs.DirEntry{Key: "foo", Value: []byte("node-a v4")}}}})
	require.Empty(t, errs)
	require.Equal(t, uint64(1), kvs24280Entry(t, s, "foo").LockIndex, "txn set must not reset LockIndex")

	e = kvs24280Entry(t, s, "foo")
	_, errs = s.TxnRW(7, structs.TxnOps{{KV: &structs.TxnKVOp{Verb: api.KVCAS,
		DirEnt: structs.DirEntry{Key: "foo", Value: []byte("node-a v5"),
			RaftIndex: structs.RaftIndex{ModifyIndex: e.ModifyIndex}}}}})
	require.Empty(t, errs)
	require.Equal(t, uint64(1), kvs24280Entry(t, s, "foo").LockIndex, "txn CAS must not reset LockIndex")

	// A plain set with identical content must be a no-op and keep ModifyIndex.
	e = kvs24280Entry(t, s, "foo")
	require.NoError(t, s.KVSSet(8, &structs.DirEntry{Key: "foo", Value: []byte("node-a v5")}))
	e2 := kvs24280Entry(t, s, "foo")
	require.Equal(t, e.ModifyIndex, e2.ModifyIndex)
	require.Equal(t, uint64(1), e2.LockIndex)

	// Client-supplied LockIndex on a plain set must be ignored.
	require.NoError(t, s.KVSSet(9, &structs.DirEntry{Key: "foo", Value: []byte("node-a v6"), LockIndex: 42}))
	require.Equal(t, uint64(1), kvs24280Entry(t, s, "foo").LockIndex)

	// Release keeps LockIndex.
	ok, err = s.KVSUnlock(10, &structs.DirEntry{Key: "foo", Value: []byte("node-a v6"), Session: session})
	require.NoError(t, err)
	require.True(t, ok)
	e = kvs24280Entry(t, s, "foo")
	require.Empty(t, e.Session)
	require.Equal(t, uint64(1), e.LockIndex)

	// Plain set after release must also keep LockIndex.
	require.NoError(t, s.KVSSet(11, &structs.DirEntry{Key: "foo", Value: []byte("between")}))
	require.Equal(t, uint64(1), kvs24280Entry(t, s, "foo").LockIndex, "plain set after release must not reset LockIndex")

	// Re-acquire: LockIndex becomes 2, not a repeat of 1.
	ok, err = s.KVSLock(12, &structs.DirEntry{Key: "foo", Value: []byte("node-a"), Session: session})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, uint64(2), kvs24280Entry(t, s, "foo").LockIndex)

	// Session invalidation with release behavior keeps LockIndex.
	require.NoError(t, s.SessionDestroy(13, session, nil))
	e = kvs24280Entry(t, s, "foo")
	require.Empty(t, e.Session)
	require.Equal(t, uint64(2), e.LockIndex)

	// Deleting and recreating the key starts LockIndex over at 0, then 1 on acquire.
	require.NoError(t, s.KVSDelete(14, "foo", nil))
	require.NoError(t, s.KVSSet(15, &structs.DirEntry{Key: "foo", Value: []byte("new")}))
	require.Equal(t, uint64(0), kvs24280Entry(t, s, "foo").LockIndex)
	session2 := testUUID()
	require.NoError(t, s.SessionCreate(16, &structs.Session{ID: session2, Node: "node1"}))
	ok, err = s.KVSLock(17, &structs.DirEntry{Key: "foo", Value: []byte("new"), Session: session2})
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, uint64(1), kvs24280Entry(t, s, "foo").LockIndex)
}
