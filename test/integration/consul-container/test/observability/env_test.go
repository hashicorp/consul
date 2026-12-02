// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package observability

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
	libtopology "github.com/hashicorp/consul/test/integration/consul-container/libs/topology"
	"github.com/hashicorp/consul/test/integration/consul-container/libs/utils"
)

// newEnv starts a one server datacenter with the given server configuration.
func newEnv(t *testing.T, serverHCL string, acls bool) *env {
	t.Helper()

	cluster, _, _ := libtopology.NewClusterWithConfig(t, &libtopology.ClusterConfig{
		NumServers: 1,
		NumClients: 0,
		BuildOpts: &libcluster.BuildOptions{
			Datacenter: "dc1",
			ACLEnabled: acls,
		},
	}, serverHCL, "")

	agent := cluster.Agents[0]
	return &env{
		admin:     agent.GetClient(),
		mgmtToken: cluster.TokenBootstrap,
		addr:      utils.HostPort(agent.GetAPIClientConfig().Address),
		tokenClient: func(t *testing.T, token string) *api.Client {
			t.Helper()
			c, err := agent.NewClient(token, false)
			require.NoError(t, err)
			return c
		},
		shell: func(t *testing.T, token, script string) (string, int) {
			t.Helper()
			wrapper := `if [ -n "$1" ]; then export CONSUL_HTTP_TOKEN="$1"; fi; shift; eval "$1"`
			res, err := libcluster.ExecCombined(context.Background(), agent, "sh", "-c", wrapper, "sh", token, script)
			require.NoError(t, err)
			return res.Output, res.ExitCode
		},
	}
}
