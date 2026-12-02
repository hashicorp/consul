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
)

// monitorWhile runs `consul monitor` with args for a few seconds, runs trigger
// once the monitor is connected, and returns what the monitor printed.
func monitorWhile(t *testing.T, e *env, token, args, trigger string) string {
	t.Helper()
	script := fmt.Sprintf(`consul monitor %s & P=$!; sleep 4; %s; sleep 3; kill $P; wait $P 2>/dev/null; true`, args, trigger)
	out, code := e.shell(t, token, script)
	require.Equal(t, 0, code, out)
	return out
}

// Both of these make the agent log: a request that is served, and one that is
// rejected.
const logTrigger = `consul kv put monitor-marker 1 >/dev/null; consul force-leave no-such-node >/dev/null 2>&1`

// TestMonitor_CLI verifies `consul monitor`: it streams the agent's logs live,
// at the level that is asked for rather than the level the agent runs at, and
// can print them as JSON.
func TestMonitor_CLI(t *testing.T) {
	e := newEnv(t, "", false)

	t.Run("debug level shows the requests the agent serves", func(t *testing.T) {
		out := monitorWhile(t, e, "", "-log-level=debug", logTrigger)

		require.Contains(t, out, "[DEBUG]")
		require.Contains(t, out, "url=/v1/kv/monitor-marker")
		require.Contains(t, out, "[ERROR]")
		require.Contains(t, out, "url=/v1/agent/force-leave/no-such-node")
	})

	t.Run("a higher level filters out the lower ones", func(t *testing.T) {
		out := monitorWhile(t, e, "", "-log-level=error", logTrigger)

		require.Contains(t, out, "[ERROR]")
		require.Contains(t, out, "url=/v1/agent/force-leave/no-such-node")
		for _, level := range []string{"[DEBUG]", "[TRACE]", "[INFO]", "[WARN]"} {
			require.NotContains(t, out, level)
		}
		require.NotContains(t, out, "monitor-marker")
	})

	t.Run("JSON output has one structured entry per line", func(t *testing.T) {
		out := monitorWhile(t, e, "", "-log-level=debug -log-json", logTrigger)

		var sawMarker bool
		for _, line := range lines(out) {
			var entry map[string]interface{}
			require.NoError(t, json.Unmarshal([]byte(line), &entry), "not JSON: %s", line)
			for _, field := range []string{"@level", "@message", "@module", "@timestamp"} {
				require.Contains(t, entry, field, line)
			}
			if entry["url"] == "/v1/kv/monitor-marker" {
				sawMarker = true
				require.Equal(t, "debug", entry["@level"])
			}
		}
		require.True(t, sawMarker, "the request made while monitoring is in the output:\n%s", out)
	})

	t.Run("an unknown level is refused", func(t *testing.T) {
		out, code := e.shell(t, "", "consul monitor -log-level=bogus")
		require.NotEqual(t, 0, code)
		require.Contains(t, out, "Unknown log level: bogus")
	})
}

// TestMonitor_API verifies the monitor endpoint through the API client, which
// is what tools other than the CLI use.
func TestMonitor_API(t *testing.T) {
	e := newEnv(t, "", false)

	for name, monitor := range map[string]func(*api.Agent, <-chan struct{}) (chan string, error){
		"text": func(a *api.Agent, stop <-chan struct{}) (chan string, error) { return a.Monitor("debug", stop, nil) },
		"json": func(a *api.Agent, stop <-chan struct{}) (chan string, error) {
			return a.MonitorJSON("debug", stop, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			stop := make(chan struct{})
			defer close(stop)
			logs, err := monitor(e.admin.Agent(), stop)
			require.NoError(t, err)

			// Writes are repeated because only logs produced after the monitor
			// connected are streamed.
			done := make(chan struct{})
			defer close(done)
			go func() {
				for {
					select {
					case <-done:
						return
					case <-time.After(500 * time.Millisecond):
						_, _ = e.admin.KV().Put(&api.KVPair{Key: "monitor-api-marker", Value: []byte("1")}, nil)
					}
				}
			}()

			timeout := time.After(30 * time.Second)
			for {
				select {
				case line := <-logs:
					if !strings.Contains(line, "monitor-api-marker") {
						continue
					}
					if name == "json" {
						require.True(t, json.Valid([]byte(line)), line)
					} else {
						require.Contains(t, line, "[DEBUG]")
					}
					return
				case <-timeout:
					require.FailNow(t, "the request made while monitoring never appeared in the stream")
				}
			}
		})
	}
}
