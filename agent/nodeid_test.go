// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hashicorp/consul/agent/config"
	"github.com/hashicorp/consul/sdk/testutil"
	"github.com/hashicorp/consul/types"
	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-uuid"
	"github.com/stretchr/testify/require"
)

func TestNewNodeIDFromConfig(t *testing.T) {
	logger := hclog.New(nil)
	tmpDir := testutil.TempDir(t, "")
	cfg := &config.RuntimeConfig{
		DataDir: tmpDir,
	}

	var randomNodeID types.NodeID
	t.Run("a new ID is generated when none is specified", func(t *testing.T) {
		var err error
		randomNodeID, err = newNodeIDFromConfig(cfg, logger)
		require.NoError(t, err)

		_, err = uuid.ParseUUID(string(randomNodeID))
		require.NoError(t, err)
	})

	t.Run("running again should get the NodeID that was persisted to disk", func(t *testing.T) {
		nodeID, err := newNodeIDFromConfig(cfg, logger)
		require.NoError(t, err)
		require.NotEqual(t, nodeID, "")
		require.Equal(t, nodeID, randomNodeID)
	})

	t.Run("invalid NodeID in config", func(t *testing.T) {
		cfg.NodeID = "nope"
		_, err := newNodeIDFromConfig(cfg, logger)
		require.Error(t, err)
		require.Contains(t, err.Error(), "specified NodeID is invalid")
	})

	t.Run("valid NodeID in config", func(t *testing.T) {
		newID, err := uuid.GenerateUUID()
		require.NoError(t, err)

		cfg.NodeID = types.NodeID(strings.ToUpper(newID))
		nodeID, err := newNodeIDFromConfig(cfg, logger)
		require.NoError(t, err)
		require.Equal(t, string(nodeID), newID)
	})

	t.Run("invalid NodeID in file", func(t *testing.T) {
		cfg.NodeID = ""
		filename := filepath.Join(cfg.DataDir, "node-id")
		err := os.WriteFile(filename, []byte("adf4238a!882b!9ddc!4a9d!5b6758e4159e"), 0600)
		require.NoError(t, err)

		_, err = newNodeIDFromConfig(cfg, logger)
		require.Error(t, err)
		require.Contains(t, err.Error(), fmt.Sprintf("NodeID in %s is invalid", filename))
	})

	t.Run("valid NodeID in file", func(t *testing.T) {
		cfg.NodeID = ""
		filename := filepath.Join(cfg.DataDir, "node-id")
		err := os.WriteFile(filename, []byte("ADF4238a-882b-9ddc-4a9d-5b6758e4159e"), 0600)
		require.NoError(t, err)

		nodeID, err := newNodeIDFromConfig(cfg, logger)
		require.NoError(t, err)
		require.Equal(t, string(nodeID), "adf4238a-882b-9ddc-4a9d-5b6758e4159e")
	})
}

func TestAgent_NodeIDPersistedAtomically(t *testing.T) {
	logger := hclog.New(nil)
	tmpDir := testutil.TempDir(t, "node-id-atomic")
	cfg := &config.RuntimeConfig{
		DataDir:           tmpDir,
		DisableHostNodeID: true,
	}

	nodeID, err := newNodeIDFromConfig(cfg, logger)
	require.NoError(t, err)
	_, err = uuid.ParseUUID(string(nodeID))
	require.NoError(t, err)

	filename := filepath.Join(tmpDir, "node-id")
	raw, err := os.ReadFile(filename)
	require.NoError(t, err)
	require.Equal(t, string(nodeID), string(raw))

	if runtime.GOOS != "windows" {
		info, err := os.Stat(filename)
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}

	entries, err := os.ReadDir(tmpDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "node-id", entries[0].Name())
	for _, entry := range entries {
		require.False(t, strings.HasSuffix(entry.Name(), ".tmp"), "temporary file left behind: %s", entry.Name())
	}
}

func TestAgent_NodeIDWriteFailureLeavesNoPartialFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permission bits are not reliable on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can write to directories without write permission")
	}

	logger := hclog.New(nil)

	t.Run("unwritable data directory", func(t *testing.T) {
		tmpDir := testutil.TempDir(t, "node-id-unwritable")
		require.NoError(t, os.Chmod(tmpDir, 0555))
		t.Cleanup(func() {
			_ = os.Chmod(tmpDir, 0755)
		})

		cfg := &config.RuntimeConfig{
			DataDir:           tmpDir,
			DisableHostNodeID: true,
		}
		_, err := newNodeIDFromConfig(cfg, logger)
		require.Error(t, err)
		require.Contains(t, err.Error(), "failed to write NodeID to disk")

		_, statErr := os.Stat(filepath.Join(tmpDir, "node-id"))
		require.ErrorIs(t, statErr, os.ErrNotExist)

		entries, err := os.ReadDir(tmpDir)
		require.NoError(t, err)
		require.Empty(t, entries)
	})

	t.Run("data directory path is a file", func(t *testing.T) {
		tmpDir := testutil.TempDir(t, "node-id-datadir-file")
		dataPath := filepath.Join(tmpDir, "not-a-dir")
		require.NoError(t, os.WriteFile(dataPath, []byte("x"), 0600))

		cfg := &config.RuntimeConfig{
			DataDir:           dataPath,
			DisableHostNodeID: true,
		}
		_, err := newNodeIDFromConfig(cfg, logger)
		require.Error(t, err)

		_, statErr := os.Stat(filepath.Join(dataPath, "node-id"))
		require.Error(t, statErr)

		raw, err := os.ReadFile(dataPath)
		require.NoError(t, err)
		require.Equal(t, []byte("x"), raw)
	})
}

func TestAgent_NodeIDCreatesMissingDataDir(t *testing.T) {
	logger := hclog.New(nil)
	tmpDir := testutil.TempDir(t, "node-id-missing-dir")
	dataDir := filepath.Join(tmpDir, "nested", "data")
	cfg := &config.RuntimeConfig{
		DataDir:           dataDir,
		DisableHostNodeID: true,
	}

	nodeID, err := newNodeIDFromConfig(cfg, logger)
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(dataDir, "node-id"))
	require.NoError(t, err)
	require.Equal(t, string(nodeID), string(raw))

	entries, err := os.ReadDir(dataDir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "node-id", entries[0].Name())
}

func TestAgent_NodeIDIgnoresLeftoverTempFile(t *testing.T) {
	logger := hclog.New(nil)
	tmpDir := testutil.TempDir(t, "node-id-leftover-tmp")
	leftover := filepath.Join(tmpDir, "node-id-leftover.tmp")
	require.NoError(t, os.WriteFile(leftover, []byte("partial"), 0600))

	cfg := &config.RuntimeConfig{
		DataDir:           tmpDir,
		DisableHostNodeID: true,
	}
	nodeID, err := newNodeIDFromConfig(cfg, logger)
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(tmpDir, "node-id"))
	require.NoError(t, err)
	require.Equal(t, string(nodeID), string(raw))

	leftoverRaw, err := os.ReadFile(leftover)
	require.NoError(t, err)
	require.Equal(t, []byte("partial"), leftoverRaw)
}

func TestAgent_NodeIDEmptyFileRemainsInvalid(t *testing.T) {
	logger := hclog.New(nil)
	tmpDir := testutil.TempDir(t, "node-id-empty")
	filename := filepath.Join(tmpDir, "node-id")
	require.NoError(t, os.WriteFile(filename, []byte{}, 0600))

	cfg := &config.RuntimeConfig{DataDir: tmpDir}
	_, err := newNodeIDFromConfig(cfg, logger)
	require.Error(t, err)
	require.Contains(t, err.Error(), fmt.Sprintf("NodeID in %s is invalid", filename))
}

func TestMakeNodeID(t *testing.T) {
	logger := hclog.New(nil)

	var randomID string
	t.Run("Random ID when HostNodeID is disabled", func(t *testing.T) {
		var err error
		randomID, err = makeNodeID(logger, true)
		require.NoError(t, err)

		_, err = uuid.ParseUUID(randomID)
		require.NoError(t, err)

		another, err := makeNodeID(logger, true)
		require.NoError(t, err)
		require.NotEqual(t, randomID, another)
	})

	t.Run("host-based ID when HostNodeID is enabled", func(t *testing.T) {
		id, err := makeNodeID(logger, false)
		require.NoError(t, err)
		require.NotEqual(t, randomID, id)

		another, err := makeNodeID(logger, false)
		require.NoError(t, err)
		require.Equal(t, id, another)
	})
}
