// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// commandCoverage names, for every top-level command of the consul binary, the
// acceptance test that drives it against a live agent, or why it has none.
// TestCLI_Inventory fails when a command is added or removed without this
// table being updated, so that every command gets a decision.
var commandCoverage = map[string]string{
	"acl":          "test/acl: TestACL_CLI, TestACL_LoginCLI",
	"agent":        "every container test runs `consul agent`",
	"catalog":      "this suite: TestCLI_Catalog",
	"config":       "test/connect: TestConfigEntries_CLI",
	"connect":      "test/connect (envoy, proxy, expose), test/connectca: TestConnectCA_CLI",
	"debug":        "test/observability: TestDebug_Bundle, TestDebug_Options",
	"event":        "test/kv: TestEvents_CLI",
	"exec":         "test/session: TestExec_CLI",
	"force-leave":  "test/cluster: TestMembership_LeaveAndForceLeave",
	"info":         "this suite: TestCLI_Info",
	"intention":    "this suite: TestCLI_Intentions",
	"join":         "this suite: TestCLI_Join",
	"keygen":       "this suite: TestCLI_Offline",
	"keyring":      "test/security: TestKeyring_CLI",
	"kv":           "test/kv: TestKV_CLI",
	"leave":        "test/cluster: TestMembership_LeaveAndForceLeave",
	"lock":         "test/session: TestLock_CLI",
	"login":        "test/acl: TestACL_LoginCLI",
	"logout":       "test/acl: TestACL_LoginCLI",
	"maint":        "this suite: TestCLI_Maintenance",
	"members":      "test/cluster: TestMembership_RaftConfiguration",
	"monitor":      "test/observability: TestMonitor_CLI",
	"operator":     "test/cluster, test/ops: raft, autopilot, usage, feature, utilization",
	"peering":      "this suite: TestCLI_Peering",
	"reload":       "test/ops: TestReload_Services",
	"resource":     "excluded: the v2 resource API is parked, see the plan",
	"rtt":          "test/kv: TestCoordinates_RTTCLI",
	"services":     "this suite: TestCLI_Services",
	"snapshot":     "test/snapshot: TestSnapshot_CLI",
	"tls":          "this suite: TestCLI_Offline",
	"troubleshoot": "test/troubleshoot: TestTroubleshootProxy (needs Envoy)",
	"validate":     "this suite: TestCLI_Offline",
	"version":      "this suite: TestCLI_Offline",
	"watch":        "test/session: TestWatch_CLI",
}

// listedCommands returns the commands that `consul --help` lists.
func listedCommands(t *testing.T, e *env) []string {
	t.Helper()
	out, _ := e.shell(t, "consul --help 2>&1")

	_, list, ok := strings.Cut(out, "Available commands are:")
	require.True(t, ok, "unexpected help output: %s", out)

	var names []string
	for _, row := range fields(list) {
		names = append(names, row[0])
	}
	sort.Strings(names)
	return names
}

// TestCLI_Inventory verifies that every command of the binary is accounted for
// in commandCoverage, and that every command prints its usage.
func TestCLI_Inventory(t *testing.T) {
	e := newEnv(t)
	listed := listedCommands(t, e)
	require.NotEmpty(t, listed)

	t.Run("every command has a coverage decision", func(t *testing.T) {
		var known []string
		for name := range commandCoverage {
			known = append(known, name)
		}
		sort.Strings(known)
		require.Equal(t, known, listed,
			"commands were added to or removed from the binary: update commandCoverage")
	})

	t.Run("every command prints its usage", func(t *testing.T) {
		for _, name := range listed {
			out, code := e.shell(t, "consul "+name+" -h 2>&1")
			require.Equal(t, 0, code, name)
			require.Contains(t, out, "Usage: consul "+name, name)
		}
	})

	t.Run("an unknown command is refused", func(t *testing.T) {
		out := e.fail(t, "no-such-command")
		require.Contains(t, out, "Usage: consul")
	})
}
