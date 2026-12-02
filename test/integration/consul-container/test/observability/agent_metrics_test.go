// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package observability

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil/retry"
)

// metricIndex lets a test look metrics up by name without the hostname that
// Consul puts in the names of gauges by default.
type metricIndex struct {
	gauges   map[string]api.GaugeValue
	counters map[string]api.SampledValue
	samples  map[string]api.SampledValue
}

func indexMetrics(info *api.MetricsInfo) metricIndex {
	idx := metricIndex{
		gauges:   map[string]api.GaugeValue{},
		counters: map[string]api.SampledValue{},
		samples:  map[string]api.SampledValue{},
	}
	for _, g := range info.Gauges {
		idx.gauges[g.Name] = g
	}
	for _, c := range info.Counters {
		idx.counters[c.Name] = c
	}
	for _, s := range info.Samples {
		idx.samples[s.Name] = s
	}
	return idx
}

// gauge finds a gauge by the end of its name.
func (m metricIndex) gauge(suffix string) (api.GaugeValue, bool) {
	for name, g := range m.gauges {
		if strings.HasSuffix(name, suffix) {
			return g, true
		}
	}
	return api.GaugeValue{}, false
}

func fetchMetrics(t retry.TestingTB, c *api.Client) (*api.MetricsInfo, metricIndex) {
	info, err := c.Agent().Metrics()
	require.NoError(t, err)
	return info, indexMetrics(info)
}

// TestAgentMetrics_Content verifies what a default agent reports on
// /v1/agent/metrics: the server, raft, autopilot, membership and runtime
// gauges that operators build dashboards from, and counters and timings that
// follow the traffic the agent serves.
func TestAgentMetrics_Content(t *testing.T) {
	e := newEnv(t, "", false)
	c := e.admin

	t.Run("the report carries the gauges operators rely on", func(t *testing.T) {
		eventually(t, func(r *retry.R) {
			info, idx := fetchMetrics(r, c)
			require.NotEmpty(r, info.Timestamp)

			for suffix, check := range map[string]func(float32) bool{
				".server.isLeader":                  func(v float32) bool { return v == 1 },
				".autopilot.healthy":                func(v float32) bool { return v == 1 },
				".autopilot.failure_tolerance":      func(v float32) bool { return v >= 0 },
				".members.servers":                  func(v float32) bool { return v == 1 },
				".members.clients":                  func(v float32) bool { return v == 0 },
				".raft.applied_index":               func(v float32) bool { return v > 0 },
				".raft.last_index":                  func(v float32) bool { return v > 0 },
				".runtime.num_goroutines":           func(v float32) bool { return v > 0 },
				".runtime.alloc_bytes":              func(v float32) bool { return v > 0 },
				".runtime.sys_bytes":                func(v float32) bool { return v > 0 },
				".state.nodes":                      func(v float32) bool { return v >= 1 },
				".state.services":                   func(v float32) bool { return v >= 1 },
				".state.service_instances":          func(v float32) bool { return v >= 1 },
				".state.billable_service_instances": func(v float32) bool { return v >= 0 },
			} {
				g, ok := idx.gauge(suffix)
				require.True(r, ok, "no gauge ending in %s", suffix)
				require.True(r, check(g.Value), "%s has an unexpected value %v", g.Name, g.Value)
			}

			for _, g := range info.Gauges {
				require.True(r, strings.HasPrefix(g.Name, "consul."), "gauge %s is not under the consul prefix", g.Name)
			}
		})
	})

	t.Run("the metrics follow the traffic the agent serves", func(t *testing.T) {
		const puts = 6
		for i := 0; i < puts; i++ {
			_, err := c.KV().Put(&api.KVPair{Key: "metrics/key", Value: []byte("v")}, nil)
			require.NoError(t, err)
		}

		eventually(t, func(r *retry.R) {
			_, idx := fetchMetrics(r, c)

			var httpPuts int
			for _, s := range idx.samples {
				if s.Name == "consul.api.http" && s.Labels["method"] == "PUT" && strings.HasPrefix(s.Labels["path"], "v1_kv") {
					httpPuts += s.Count
				}
			}
			require.GreaterOrEqual(r, httpPuts, puts, "consul.api.http timings for KV writes")

			rpc, ok := idx.counters["consul.rpc.request"]
			require.True(r, ok, "no consul.rpc.request counter")
			require.Greater(r, rpc.Count, 0)

			kv, ok := idx.gauge(".state.kv_entries")
			require.True(r, ok, "no kv_entries gauge")
			require.GreaterOrEqual(r, kv.Value, float32(1))
		})
	})

	t.Run("a registered service shows up in the state gauges", func(t *testing.T) {
		_, before := fetchMetrics(t, c)
		g, _ := before.gauge(".state.service_instances")

		_, err := c.Catalog().Register(&api.CatalogRegistration{
			Node: "metrics-node", Address: "192.0.2.50",
			Service: &api.AgentService{ID: "metrics-svc", Service: "metrics-svc", Port: 80},
		}, nil)
		require.NoError(t, err)

		eventually(t, func(r *retry.R) {
			_, idx := fetchMetrics(r, c)
			after, ok := idx.gauge(".state.service_instances")
			require.True(r, ok)
			require.Equal(r, g.Value+1, after.Value)
		})
	})
}

// TestAgentMetrics_TelemetryConfig verifies the telemetry settings that shape
// the metrics report: the name prefix, dropping the hostname from names,
// allowing or blocking metrics by prefix, and the Prometheus format.
func TestAgentMetrics_TelemetryConfig(t *testing.T) {
	e := newEnv(t, `telemetry {
  disable_hostname = true
  metrics_prefix = "ctia"
  prometheus_retention_time = "60s"
  prefix_filter = ["-ctia.runtime", "-ctia.state"]
}`, false)

	t.Run("names use the configured prefix and no hostname", func(t *testing.T) {
		eventually(t, func(r *retry.R) {
			info, idx := fetchMetrics(r, e.admin)

			leader, ok := idx.gauges["ctia.server.isLeader"]
			require.True(r, ok, "gauge names: %v", gaugeNames(info))
			require.Equal(r, float32(1), leader.Value)

			for name := range idx.gauges {
				require.True(r, strings.HasPrefix(name, "ctia."), name)
			}
			for name := range idx.counters {
				require.True(r, strings.HasPrefix(name, "ctia."), name)
			}
		})
	})

	t.Run("blocked prefixes are not reported", func(t *testing.T) {
		eventually(t, func(r *retry.R) {
			info, idx := fetchMetrics(r, e.admin)
			require.Contains(r, idx.gauges, "ctia.server.isLeader")

			for _, name := range gaugeNames(info) {
				require.False(r, strings.HasPrefix(name, "ctia.runtime."), name)
				require.False(r, strings.HasPrefix(name, "ctia.state."), name)
			}
		})
	})

	t.Run("the Prometheus format is served under the same prefix", func(t *testing.T) {
		eventually(t, func(r *retry.R) {
			status, header, body := e.get(r, "", "/v1/agent/metrics?format=prometheus")
			require.Equal(r, 200, status)
			require.Contains(r, header.Get("Content-Type"), "text/plain")
			require.Contains(r, body, "# TYPE ctia_")
			require.Contains(r, body, "ctia_server_isLeader 1")
			require.NotContains(r, body, "ctia_runtime_")
		})
	})

	t.Run("JSON stays the default format", func(t *testing.T) {
		status, header, body := e.get(t, "", "/v1/agent/metrics")
		require.Equal(t, 200, status)
		require.Contains(t, header.Get("Content-Type"), "application/json")
		require.True(t, json.Valid([]byte(body)))
	})
}

func gaugeNames(info *api.MetricsInfo) []string {
	var names []string
	for _, g := range info.Gauges {
		names = append(names, g.Name)
	}
	return names
}

// TestAgentMetrics_Stream verifies /v1/agent/metrics/stream: it delivers a
// first report straight away and a new one every interval, each a complete
// report like the one /v1/agent/metrics returns.
func TestAgentMetrics_Stream(t *testing.T) {
	e := newEnv(t, "", false)

	// Right after start-up the first report can fail to render, so wait for a
	// healthy one before streaming.
	eventually(t, func(r *retry.R) {
		_, idx := fetchMetrics(r, e.admin)
		_, ok := idx.gauge(".server.isLeader")
		require.True(r, ok)
	})

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	stream, err := e.admin.Agent().MetricsStream(ctx)
	require.NoError(t, err)
	defer stream.Close()

	decoder := json.NewDecoder(stream)
	var frames []api.MetricsInfo
	for len(frames) < 3 {
		var frame api.MetricsInfo
		require.NoError(t, decoder.Decode(&frame), "reading frame %d", len(frames))
		frames = append(frames, frame)
	}

	for i, frame := range frames {
		require.NotEmpty(t, frame.Timestamp, "frame %d", i)
		_, ok := indexMetrics(&frame).gauge(".server.isLeader")
		require.True(t, ok, "frame %d has no isLeader gauge", i)
	}
	require.NotEqual(t, frames[0].Timestamp, frames[1].Timestamp)
	require.NotEqual(t, frames[1].Timestamp, frames[2].Timestamp)
}

// TestAgentMetrics_ACL verifies that metrics, like the other agent endpoints,
// need agent:read when ACLs are enabled.
func TestAgentMetrics_ACL(t *testing.T) {
	e := newEnv(t, "", true)

	policy := func(name, rules string) string {
		_, _, err := e.admin.ACL().PolicyCreate(&api.ACLPolicy{Name: name, Rules: rules}, nil)
		require.NoError(t, err)
		token, _, err := e.admin.ACL().TokenCreate(&api.ACLToken{Policies: []*api.ACLTokenPolicyLink{{Name: name}}}, nil)
		require.NoError(t, err)
		return token.SecretID
	}
	agentRead := policy("metrics-agent-read", `agent_prefix "" { policy = "read" }`)
	kvRead := policy("metrics-kv-read", `key_prefix "" { policy = "read" }`)

	for name, token := range map[string]string{"no token": "", "a token without agent:read": kvRead} {
		status, _, _ := e.get(t, token, "/v1/agent/metrics")
		require.Equal(t, 403, status, name)

		status, _, _ = e.get(t, token, "/v1/agent/metrics/stream")
		require.Equal(t, 403, status, name)
	}

	// A freshly started agent can fail to render its very first report, so the
	// allowed request is retried.
	eventually(t, func(r *retry.R) {
		status, _, body := e.get(r, agentRead, "/v1/agent/metrics")
		require.Equal(r, 200, status, body)
	})

	_, err := e.tokenClient(t, agentRead).Agent().MetricsStream(context.Background())
	require.NoError(t, err)
}
