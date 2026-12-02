// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package observability

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil/retry"
)

// The shortest capture `consul debug` accepts.
const debugFlags = "-duration=11s -interval=5s"

// debugOutput returns a unique output path so that runs never collide.
func debugOutput(name string) string {
	return fmt.Sprintf("/tmp/ctia-debug-%s-%d", name, time.Now().UnixNano())
}

// archiveEntries lists the files in a debug archive, relative to its root
// directory.
func archiveEntries(t *testing.T, e *env, token, archive string) []string {
	t.Helper()
	out, code := e.shell(t, token, "tar tzf "+archive)
	require.Equal(t, 0, code, out)

	var entries []string
	for _, line := range lines(out) {
		if _, rel, ok := strings.Cut(strings.TrimSuffix(line, "/"), "/"); ok {
			entries = append(entries, rel)
		}
	}
	return entries
}

// archiveJSON reads and decodes one file of a debug archive.
func archiveJSON(t *testing.T, e *env, archive, root, name string, into interface{}) {
	t.Helper()
	out, code := e.shell(t, "", fmt.Sprintf("tar -xzOf %s %s/%s", archive, root, name))
	require.Equal(t, 0, code, out)
	require.NoError(t, json.Unmarshal([]byte(out), into), "%s: %s", name, out)
}

// TestDebug_Bundle verifies the archive that `consul debug` writes for an agent
// with default settings.
func TestDebug_Bundle(t *testing.T) {
	e := newEnv(t, "", false)
	node, err := e.admin.Agent().NodeName()
	require.NoError(t, err)

	// Right after start-up the first metrics report can fail to render, which
	// would leave the capture without metrics.
	eventually(t, func(r *retry.R) {
		_, idx := fetchMetrics(r, e.admin)
		_, ok := idx.gauge(".server.isLeader")
		require.True(r, ok)
	})

	output := debugOutput("bundle")
	root := output[strings.LastIndex(output, "/")+1:]
	archive := output + ".tar.gz"
	t.Cleanup(func() { e.shell(t, "", "rm -rf "+output+"*") })

	out, code := e.shell(t, "", "consul debug "+debugFlags+" -output="+output)
	require.Equal(t, 0, code, out)
	require.Contains(t, out, "Saved debug archive: "+archive)
	require.Contains(t, out, "Capture: 'metrics, logs, host, agent, members'")
	require.Contains(t, out, "Unable to capture pprof. Set enable_debug to true", "profiles are only captured when the agent allows debugging")

	t.Run("the archive holds the static captures and nothing else", func(t *testing.T) {
		require.ElementsMatch(t, []string{
			"agent.json", "consul.log", "host.json", "index.json", "listpeers.json", "members.json", "metrics.json", "ports.json",
		}, archiveEntries(t, e, "", archive))
	})

	t.Run("the index describes the capture", func(t *testing.T) {
		var index struct {
			Version  int
			Interval string
			Duration string
			Targets  []string
		}
		archiveJSON(t, e, archive, root, "index.json", &index)

		require.Equal(t, 1, index.Version)
		require.Equal(t, "5s", index.Interval)
		require.ElementsMatch(t, []string{"metrics", "logs", "host", "agent", "members"}, index.Targets)
	})

	t.Run("the agent and its members are described", func(t *testing.T) {
		var agentInfo struct {
			Config map[string]interface{}
		}
		archiveJSON(t, e, archive, root, "agent.json", &agentInfo)
		require.Equal(t, node, agentInfo.Config["NodeName"])
		require.Equal(t, "dc1", agentInfo.Config["Datacenter"])
		require.Equal(t, true, agentInfo.Config["Server"])

		var members []map[string]interface{}
		archiveJSON(t, e, archive, root, "members.json", &members)
		require.Len(t, members, 1)
		require.Contains(t, members[0]["Name"], node)

		// Despite its name, listpeers.json holds the text of `consul operator raft list-peers`.
		peers, code := e.shell(t, "", fmt.Sprintf("tar -xzOf %s %s/listpeers.json", archive, root))
		require.Equal(t, 0, code, peers)
		require.Contains(t, peers, node)
		require.Contains(t, peers, "leader")
	})

	t.Run("metrics and logs were captured", func(t *testing.T) {
		var metrics api.MetricsInfo
		archiveJSON(t, e, archive, root, "metrics.json", &metrics)
		_, ok := indexMetrics(&metrics).gauge(".server.isLeader")
		require.True(t, ok)

		log, code := e.shell(t, "", fmt.Sprintf("tar -xzOf %s %s/consul.log", archive, root))
		require.Equal(t, 0, code)
		require.NotEmpty(t, lines(log), "the log capture is empty")

		var host map[string]interface{}
		archiveJSON(t, e, archive, root, "host.json", &host)
		require.NotEmpty(t, host)
	})
}

// TestDebug_Options verifies selecting what is captured, writing a plain
// directory instead of an archive, and the refusals for bad settings.
func TestDebug_Options(t *testing.T) {
	e := newEnv(t, "", false)

	t.Run("capture selects the targets and archive=false writes a directory", func(t *testing.T) {
		output := debugOutput("dir")
		t.Cleanup(func() { e.shell(t, "", "rm -rf "+output+"*") })

		out, code := e.shell(t, "", "consul debug "+debugFlags+" -capture=agent -capture=members -archive=false -output="+output)
		require.Equal(t, 0, code, out)
		require.Contains(t, out, "Capture: 'agent, members'")

		listing, code := e.shell(t, "", "ls "+output)
		require.Equal(t, 0, code, listing)
		require.ElementsMatch(t, []string{"agent.json", "index.json", "listpeers.json", "members.json", "ports.json"}, lines(listing))
	})

	t.Run("bad settings are refused before anything is captured", func(t *testing.T) {
		for name, tc := range map[string]struct{ flags, want string }{
			"an unknown target":                    {"-capture=bogus", "target not found: bogus"},
			"an interval longer than the duration": {"-duration=11s -interval=20s", "must be longer than interval"},
			"a duration that is too short":         {"-duration=5s -interval=5s", "duration must be longer than 10s"},
		} {
			output := debugOutput("bad")
			out, code := e.shell(t, "", "consul debug "+tc.flags+" -output="+output)
			require.NotEqual(t, 0, code, name)
			require.Contains(t, out, "Capture validation failed", name)
			require.Contains(t, out, tc.want, name)

			listing, _ := e.shell(t, "", "ls "+output+"* 2>&1")
			require.Contains(t, listing, "No such file", "%s must not leave output behind", name)
		}
	})
}

// TestDebug_Pprof verifies that profiles are captured when the agent has
// debugging enabled: one set at the start of the capture and a heap and
// goroutine profile at every interval.
func TestDebug_Pprof(t *testing.T) {
	e := newEnv(t, `enable_debug = true`, false)

	output := debugOutput("pprof")
	archive := output + ".tar.gz"
	t.Cleanup(func() { e.shell(t, "", "rm -rf "+output+"*") })

	out, code := e.shell(t, "", "consul debug "+debugFlags+" -output="+output)
	require.Equal(t, 0, code, out)
	require.Contains(t, out, "Capture: 'metrics, logs, pprof, host, agent, members'")
	require.NotContains(t, out, "Unable to capture pprof")

	entries := archiveEntries(t, e, "", archive)
	require.Contains(t, entries, "profile.prof")
	require.Contains(t, entries, "trace.out")

	perInterval := map[string][]string{}
	for _, entry := range entries {
		if dir, file, ok := strings.Cut(entry, "/"); ok {
			perInterval[dir] = append(perInterval[dir], file)
		}
	}
	require.GreaterOrEqual(t, len(perInterval), 2, "a profile set for every interval: %v", entries)
	for dir, files := range perInterval {
		require.ElementsMatch(t, []string{"goroutine.prof", "heap.prof"}, files, dir)
	}
}

// TestDiagnostics_ACL verifies what the diagnostic tools need when ACLs are
// enabled: agent:read for monitor and debug, and operator:read and node:read
// as well for a complete debug capture.
func TestDiagnostics_ACL(t *testing.T) {
	e := newEnv(t, "", true)

	policy := func(name, rules string) string {
		_, _, err := e.admin.ACL().PolicyCreate(&api.ACLPolicy{Name: name, Rules: rules}, nil)
		require.NoError(t, err)
		token, _, err := e.admin.ACL().TokenCreate(&api.ACLToken{Policies: []*api.ACLTokenPolicyLink{{Name: name}}}, nil)
		require.NoError(t, err)
		return token.SecretID
	}
	kvRead := policy("diag-kv-read", `key_prefix "" { policy = "read" }`)
	agentRead := policy("diag-agent-read", `agent_prefix "" { policy = "read" }`)
	full := policy("diag-full", `agent_prefix "" { policy = "read" }
operator = "read"
node_prefix "" { policy = "read" }`)

	t.Run("monitor needs agent:read", func(t *testing.T) {
		for name, token := range map[string]string{"no token": "", "a token without agent:read": kvRead} {
			out, code := e.shell(t, token, "consul monitor -log-level=info")
			require.NotEqual(t, 0, code, name)
			require.Contains(t, out, "403", name)
			require.Contains(t, out, "agent:read", name)

			_, err := e.tokenClient(t, token).Agent().Monitor("info", make(chan struct{}), nil)
			require.Error(t, err, name)
		}

		stop := make(chan struct{})
		defer close(stop)
		_, err := e.tokenClient(t, agentRead).Agent().Monitor("info", stop, nil)
		require.NoError(t, err)
	})

	t.Run("debug is refused without agent:read", func(t *testing.T) {
		out, code := e.shell(t, "", "consul debug "+debugFlags+" -capture=agent -output="+debugOutput("acl-denied"))
		require.NotEqual(t, 0, code)
		require.Contains(t, out, "Capture validation failed")
		require.Contains(t, out, "agent:read")
	})

	t.Run("a token that can read the agent, operator and nodes gets a bundle", func(t *testing.T) {
		output := debugOutput("acl-full")
		t.Cleanup(func() { e.shell(t, "", "rm -rf "+output+"*") })

		out, code := e.shell(t, full, "consul debug "+debugFlags+" -output="+output)
		require.Equal(t, 0, code, out)
		require.Contains(t, out, "Saved debug archive")
		require.NotContains(t, out, "failed")

		require.Contains(t, archiveEntries(t, e, full, output+".tar.gz"), "listpeers.json")
	})
}
