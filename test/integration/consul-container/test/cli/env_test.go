// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
	libtopology "github.com/hashicorp/consul/test/integration/consul-container/libs/topology"
)

// newEnv starts a one server datacenter.
func newEnv(t *testing.T) *env {
	t.Helper()

	cluster, _, _ := libtopology.NewClusterWithConfig(t, &libtopology.ClusterConfig{
		NumServers: 1,
		NumClients: 0,
		BuildOpts: &libcluster.BuildOptions{
			Datacenter: "dc1",
		},
	}, "", "")

	agent := cluster.Agents[0]
	return &env{
		admin: agent.GetClient(),
		shell: func(t *testing.T, script string) (string, int) {
			t.Helper()
			res, err := libcluster.ExecCombined(context.Background(), agent, "sh", "-c", script)
			require.NoError(t, err)
			return res.Output, res.ExitCode
		},
	}
}
