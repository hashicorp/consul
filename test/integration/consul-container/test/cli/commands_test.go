// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil/retry"
)

// TestCLI_Offline verifies the commands that do not need a running agent:
// version, keygen, validate and the TLS helpers.
func TestCLI_Offline(t *testing.T) {
	e := newEnv(t)

	t.Run("version prints the build in text and JSON", func(t *testing.T) {
		out := e.run(t, "version")
		require.Contains(t, out, "Consul v")
		require.Contains(t, out, "Protocol")

		var version map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(e.run(t, "version -format=json")), &version))
		require.NotEmpty(t, version["Version"])
	})

	t.Run("keygen prints a new 32 byte key every time", func(t *testing.T) {
		first := strings.TrimSpace(e.run(t, "keygen"))
		second := strings.TrimSpace(e.run(t, "keygen"))

		key, err := base64.StdEncoding.DecodeString(first)
		require.NoError(t, err)
		require.Len(t, key, 32)
		require.NotEqual(t, first, second)
	})

	t.Run("validate accepts good configuration and explains bad configuration", func(t *testing.T) {
		dir := e.workDir(t)
		e.writeFile(t, dir+"/good.hcl", "datacenter = \"dc1\"\ndata_dir = \"/tmp/ctia-validate\"\nbind_addr = \"127.0.0.1\"\n")
		e.writeFile(t, dir+"/syntax.hcl", "datacenter = \ndata_dir = \"/tmp/ctia-validate\"\nbind_addr = \"127.0.0.1\"\n")
		e.writeFile(t, dir+"/unknown.hcl", "data_dir = \"/tmp/ctia-validate\"\nbind_addr = \"127.0.0.1\"\nbogus_key = 1\n")

		require.Contains(t, e.run(t, "validate "+dir+"/good.hcl"), "Configuration is valid!")
		require.Contains(t, e.fail(t, "validate "+dir+"/syntax.hcl"), "Config validation failed")

		out := e.fail(t, "validate "+dir+"/unknown.hcl")
		require.Contains(t, out, "Config validation failed")
		require.Contains(t, out, "invalid config key bogus_key")

		require.Contains(t, e.fail(t, "validate "+dir+"/missing.hcl"), "Config validation failed")
	})

	t.Run("tls creates a CA and certificates signed by it", func(t *testing.T) {
		dir := e.workDir(t)

		require.NotContains(t, e.fail(t, "tls cert create -server -dc dc1"), "Saved", "a certificate needs a CA to be signed by")

		out, code := e.shell(t, "cd "+dir+" && consul tls ca create && consul tls cert create -server -dc dc1 && consul tls cert create -client -dc dc1 && ls")
		require.Equal(t, 0, code, out)
		for _, file := range []string{
			"consul-agent-ca.pem", "consul-agent-ca-key.pem",
			"dc1-server-consul-0.pem", "dc1-server-consul-0-key.pem",
			"dc1-client-consul-0.pem", "dc1-client-consul-0-key.pem",
		} {
			require.Contains(t, out, file)
		}

		pem, code := e.shell(t, "head -1 "+dir+"/dc1-server-consul-0.pem")
		require.Equal(t, 0, code, pem)
		require.Contains(t, pem, "BEGIN CERTIFICATE")
	})
}

// TestCLI_Info verifies `consul info`, the agent's self-description.
func TestCLI_Info(t *testing.T) {
	e := newEnv(t)

	out := e.run(t, "info")
	for _, section := range []string{"agent:", "build:", "consul:", "raft:", "runtime:", "serf_lan:", "serf_wan:"} {
		require.Contains(t, out, section)
	}
	require.Contains(t, out, "server = true")
	require.Contains(t, out, "leader = true")
}

// TestCLI_Catalog verifies the catalog commands.
func TestCLI_Catalog(t *testing.T) {
	e := newEnv(t)
	node, err := e.admin.Agent().NodeName()
	require.NoError(t, err)

	_, err = e.admin.Catalog().Register(&api.CatalogRegistration{
		Node: "catalog-node", Address: "192.0.2.7",
		Service: &api.AgentService{ID: "catalog-1", Service: "catalog-svc", Port: 80, Tags: []string{"blue"}},
	}, nil)
	require.NoError(t, err)

	require.Equal(t, "dc1", strings.TrimSpace(e.run(t, "catalog datacenters")))

	nodes := e.run(t, "catalog nodes")
	require.Contains(t, nodes, node)
	require.Contains(t, nodes, "catalog-node")
	require.Contains(t, nodes, "192.0.2.7")

	services := e.run(t, "catalog services")
	require.Contains(t, services, "consul")
	require.Contains(t, services, "catalog-svc")

	tagged := e.run(t, "catalog services -tags")
	require.Contains(t, tagged, "blue")

	byService := e.run(t, "catalog nodes -service=catalog-svc")
	require.Contains(t, byService, "catalog-node")
	require.NotContains(t, byService, node)

	detailed := e.run(t, "catalog nodes -detailed")
	require.Contains(t, detailed, "TaggedAddresses")
}

// TestCLI_Services verifies registering and deregistering services at an agent
// from the command line.
func TestCLI_Services(t *testing.T) {
	e := newEnv(t)
	dir := e.workDir(t)

	out := e.run(t, "services register -name=flag-svc -port=8080 -tag=a -tag=b")
	require.Contains(t, out, "Registered service: flag-svc")

	e.writeFile(t, dir+"/file-svc.hcl", `service {
  name = "file-svc"
  id = "file-svc-1"
  port = 9090
}`)
	require.Contains(t, e.run(t, "services register "+dir+"/file-svc.hcl"), "Registered service: file-svc")

	services, err := e.admin.Agent().Services()
	require.NoError(t, err)
	require.Equal(t, 8080, services["flag-svc"].Port)
	require.ElementsMatch(t, []string{"a", "b"}, services["flag-svc"].Tags)
	require.Equal(t, 9090, services["file-svc-1"].Port)

	eventually(t, func(r *retry.R) {
		catalog, _, err := e.admin.Catalog().Services(nil)
		require.NoError(r, err)
		require.Contains(r, catalog, "flag-svc")
		require.Contains(r, catalog, "file-svc")
	})

	require.Contains(t, e.run(t, "services deregister -id=flag-svc"), "Deregistered service: flag-svc")
	require.Contains(t, e.run(t, "services deregister -id=file-svc-1"), "Deregistered service")

	services, err = e.admin.Agent().Services()
	require.NoError(t, err)
	require.NotContains(t, services, "flag-svc")
	require.NotContains(t, services, "file-svc-1")

	e.fail(t, "services deregister -id=never-registered")
}

// TestCLI_Maintenance verifies maintenance mode for a node and for a service.
func TestCLI_Maintenance(t *testing.T) {
	e := newEnv(t)
	e.run(t, "services register -name=maint-svc -port=8081")

	checkStatus := func(id string) (string, bool) {
		checks, err := e.admin.Agent().Checks()
		require.NoError(t, err)
		check, ok := checks[id]
		if !ok {
			return "", false
		}
		return check.Status, true
	}

	t.Run("node maintenance", func(t *testing.T) {
		require.Contains(t, e.run(t, "maint -enable -reason=patching"), "Node maintenance is now enabled")

		status, ok := checkStatus("_node_maintenance")
		require.True(t, ok)
		require.Equal(t, api.HealthCritical, status)
		require.Contains(t, e.run(t, "maint"), "patching")

		require.Contains(t, e.run(t, "maint -disable"), "Node maintenance is now disabled")
		_, ok = checkStatus("_node_maintenance")
		require.False(t, ok)
	})

	t.Run("service maintenance", func(t *testing.T) {
		require.Contains(t, e.run(t, "maint -enable -service=maint-svc -reason=draining"), "Service maintenance is now enabled")

		status, ok := checkStatus("_service_maintenance:maint-svc")
		require.True(t, ok)
		require.Equal(t, api.HealthCritical, status)

		eventually(t, func(r *retry.R) {
			entries, _, err := e.admin.Health().Service("maint-svc", "", true, nil)
			require.NoError(r, err)
			require.Empty(r, entries, "a service in maintenance is not healthy")
		})

		require.Contains(t, e.run(t, "maint -disable -service=maint-svc"), "Service maintenance is now disabled")
		_, ok = checkStatus("_service_maintenance:maint-svc")
		require.False(t, ok)
	})

	t.Run("an unknown service is refused", func(t *testing.T) {
		e.fail(t, "maint -enable -service=no-such-service")
	})
}

// TestCLI_Join verifies `consul join`.
func TestCLI_Join(t *testing.T) {
	e := newEnv(t)

	self, err := e.admin.Agent().Self()
	require.NoError(t, err)
	member := self["Member"]
	addr := fmt.Sprintf("%v:%v", member["Addr"], member["Port"])

	require.Contains(t, e.run(t, "join "+addr), "Successfully joined cluster by contacting 1 nodes.")

	out := e.fail(t, "join 127.0.0.1:1")
	require.Contains(t, out, "Failed to join any nodes")
}

// TestCLI_Intentions verifies the intention commands.
func TestCLI_Intentions(t *testing.T) {
	e := newEnv(t)

	require.Contains(t, e.run(t, "intention create -allow web db"), "Created: web => db (allow)")
	require.Contains(t, e.run(t, "intention create -deny web cache"), "Created: web => cache (deny)")

	t.Run("check reports what the intentions decide", func(t *testing.T) {
		require.Contains(t, e.run(t, "intention check web db"), "Allowed")
		out, code := e.shell(t, "consul intention check web cache")
		require.NotEqual(t, 0, code, "a denied check fails")
		require.Contains(t, out, "Denied")
	})

	t.Run("get, list and match find them", func(t *testing.T) {
		get := e.run(t, "intention get web db")
		require.Contains(t, get, "Source:       web")
		require.Contains(t, get, "Destination:  db")
		require.Contains(t, get, "Action:       allow")

		list := e.run(t, "intention list")
		require.Contains(t, list, "db")
		require.Contains(t, list, "cache")

		match := e.run(t, "intention match -source web")
		require.Contains(t, match, "web => db (allow)")
		require.Contains(t, match, "web => cache (deny)")
	})

	t.Run("create refuses a duplicate and delete removes", func(t *testing.T) {
		e.fail(t, "intention create -allow web db")

		require.Contains(t, e.run(t, "intention delete web db"), "Intention deleted.")
		e.fail(t, "intention get web db")

		eventually(t, func(r *retry.R) {
			out, _ := e.shell(t, "consul intention list")
			require.NotContains(r, out, " db ")
		})
	})
}

// TestCLI_Peering verifies the peering commands on a datacenter that has no
// peer yet: generating a token creates a pending peering, which can be read,
// listed and deleted.
func TestCLI_Peering(t *testing.T) {
	e := newEnv(t)

	token := strings.TrimSpace(e.run(t, "peering generate-token -name=smoke-peer"))
	decoded, err := base64.StdEncoding.DecodeString(token)
	require.NoError(t, err, "the token is base64")
	require.Contains(t, string(decoded), "ServerAddresses")

	list := e.run(t, "peering list")
	require.Contains(t, list, "smoke-peer")
	require.Contains(t, list, "PENDING")

	read := e.run(t, "peering read -name=smoke-peer")
	require.Contains(t, read, "Name:         smoke-peer")
	require.Contains(t, read, "State:        PENDING")

	e.fail(t, "peering read -name=no-such-peer")

	require.Contains(t, e.run(t, "peering delete -name=smoke-peer"), "Successfully submitted peering connection, smoke-peer, for deletion")
	eventually(t, func(r *retry.R) {
		out, _ := e.shell(t, "consul peering list")
		require.NotContains(r, out, "smoke-peer")
	})
}
