// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
)

type uiService struct {
	Name           string
	Datacenter     string
	Nodes          []string
	InstanceCount  int
	ChecksPassing  int
	ChecksWarning  int
	ChecksCritical int
}

type uiNode struct {
	Node     string
	Address  string
	Services []struct{ ID, Service string }
	Checks   []struct{ CheckID, Status string }
}

func decode(t require.TestingT, res response, into interface{}) {
	require.Equal(t, http.StatusOK, res.status, res.body)
	require.NoError(t, json.Unmarshal([]byte(res.body), into), res.body)
}

// TestUI_InternalEndpoints verifies the endpoints that the UI is built on.
// They summarise the catalog in the shapes the pages need.
func TestUI_InternalEndpoints(t *testing.T) {
	e := newEnv(t, "")
	catalog := e.admin.Catalog()

	register := func(node, id, service, check string) {
		reg := &api.CatalogRegistration{
			Node: node, Address: "192.0.2.1",
			Service: &api.AgentService{ID: id, Service: service, Port: 80},
		}
		if check != "" {
			reg.Check = &api.AgentCheck{Node: node, CheckID: "check-" + id, Name: "check-" + id, Status: check, ServiceID: id}
		}
		_, err := catalog.Register(reg, nil)
		require.NoError(t, err)
	}
	register("ui-a", "web-a", "web", api.HealthPassing)
	register("ui-b", "web-b", "web", api.HealthCritical)
	register("ui-a", "db-1", "db", "")

	t.Run("services are summarised with their health", func(t *testing.T) {
		var services []uiService
		decode(t, e.get(t, "/v1/internal/ui/services"), &services)

		byName := map[string]uiService{}
		for _, s := range services {
			byName[s.Name] = s
		}
		require.Contains(t, byName, "consul")

		web := byName["web"]
		require.Equal(t, "dc1", web.Datacenter)
		require.ElementsMatch(t, []string{"ui-a", "ui-b"}, web.Nodes)
		require.Equal(t, 2, web.InstanceCount)
		require.Equal(t, 1, web.ChecksPassing)
		require.Equal(t, 1, web.ChecksCritical)
		require.Zero(t, web.ChecksWarning)

		db := byName["db"]
		require.Equal(t, 1, db.InstanceCount)
		require.Equal(t, []string{"ui-a"}, db.Nodes)
	})

	t.Run("nodes are listed with their services and checks", func(t *testing.T) {
		var nodes []uiNode
		decode(t, e.get(t, "/v1/internal/ui/nodes"), &nodes)

		byName := map[string]uiNode{}
		for _, n := range nodes {
			byName[n.Node] = n
		}
		require.Contains(t, byName, "ui-a")
		require.Contains(t, byName, "ui-b")

		var ids []string
		for _, s := range byName["ui-a"].Services {
			ids = append(ids, s.ID)
		}
		require.ElementsMatch(t, []string{"web-a", "db-1"}, ids)
		require.Len(t, byName["ui-b"].Checks, 1)
		require.Equal(t, api.HealthCritical, byName["ui-b"].Checks[0].Status)
	})

	t.Run("one node is described in full", func(t *testing.T) {
		var node uiNode
		decode(t, e.get(t, "/v1/internal/ui/node/ui-a"), &node)
		require.Equal(t, "ui-a", node.Node)
		require.Equal(t, "192.0.2.1", node.Address)
		require.Len(t, node.Services, 2)
		require.Len(t, node.Checks, 1)

		require.Equal(t, http.StatusNotFound, e.get(t, "/v1/internal/ui/node/no-such-node").status)
	})

	t.Run("the topology of a service has the shape the UI draws", func(t *testing.T) {
		var topology map[string]interface{}
		decode(t, e.get(t, "/v1/internal/ui/service-topology/web?kind="), &topology)

		for _, field := range []string{"Protocol", "Upstreams", "Downstreams", "FilteredByACLs", "TransparentProxy"} {
			require.Contains(t, topology, field)
		}
		require.Equal(t, "tcp", topology["Protocol"])
		require.Equal(t, false, topology["FilteredByACLs"])
	})

	t.Run("the overview answers", func(t *testing.T) {
		var overview map[string]interface{}
		decode(t, e.get(t, "/v1/internal/ui/catalog-overview"), &overview)
		for _, field := range []string{"Nodes", "Services", "Checks"} {
			require.Contains(t, overview, field)
		}
	})

	t.Run("the endpoints support blocking queries, as the UI watches them", func(t *testing.T) {
		first := e.get(t, "/v1/internal/ui/services")
		index, err := strconv.ParseUint(first.header.Get("X-Consul-Index"), 10, 64)
		require.NoError(t, err, "the response has an index")
		require.NotZero(t, index)

		start := time.Now()
		unchanged := e.get(t, fmt.Sprintf("/v1/internal/ui/services?index=%d&wait=2s", index))
		require.Equal(t, http.StatusOK, unchanged.status)
		require.GreaterOrEqual(t, time.Since(start), 1800*time.Millisecond)

		go func() {
			time.Sleep(time.Second)
			register("ui-c", "late-1", "late", "")
		}()
		start = time.Now()
		changed := e.get(t, fmt.Sprintf("/v1/internal/ui/services?index=%d&wait=20s", index))
		require.Equal(t, http.StatusOK, changed.status)
		require.Less(t, time.Since(start), 10*time.Second)
		require.Contains(t, changed.body, `"late"`)
	})
}

// TestUI_MetricsProxy verifies the proxy that lets the UI query a metrics
// provider through the agent: it forwards the paths that are allowed and
// refuses the others, and says so when the provider cannot be reached.
func TestUI_MetricsProxy(t *testing.T) {
	// The agent's own API stands in for the metrics provider, which makes the
	// forwarded answer recognisable.
	e := newEnv(t, `ui_config {
  enabled = true
  metrics_provider = "prometheus"
  metrics_proxy {
    base_url = "http://127.0.0.1:8500"
    path_allowlist = ["/v1/status/leader"]
  }
}`)

	t.Run("an allowed path is forwarded to the provider", func(t *testing.T) {
		res := e.get(t, "/v1/internal/ui/metrics-proxy/v1/status/leader")
		require.Equal(t, http.StatusOK, res.status, res.body)

		leader, err := e.admin.Status().Leader()
		require.NoError(t, err)
		require.Contains(t, res.body, leader)
	})

	t.Run("a path that is not allowed is refused", func(t *testing.T) {
		res := e.get(t, "/v1/internal/ui/metrics-proxy/v1/agent/self")
		require.Equal(t, http.StatusForbidden, res.status)
		require.NotContains(t, res.body, "DebugConfig")
	})
}

// TestUI_MetricsProxy_ProviderDown verifies the answer when the provider
// behind the proxy cannot be reached.
func TestUI_MetricsProxy_ProviderDown(t *testing.T) {
	e := newEnv(t, `ui_config {
  enabled = true
  metrics_provider = "prometheus"
  metrics_proxy {
    base_url = "http://127.0.0.1:9"
  }
}`)

	res := e.get(t, "/v1/internal/ui/metrics-proxy/api/v1/query")
	require.Equal(t, http.StatusBadGateway, res.status, res.body)
}
