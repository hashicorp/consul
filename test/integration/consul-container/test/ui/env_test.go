// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"testing"

	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
	libtopology "github.com/hashicorp/consul/test/integration/consul-container/libs/topology"
	"github.com/hashicorp/consul/test/integration/consul-container/libs/utils"
)

// newEnv starts a one server datacenter with the given server configuration.
func newEnv(t *testing.T, serverHCL string) *env {
	t.Helper()

	cluster, _, _ := libtopology.NewClusterWithConfig(t, &libtopology.ClusterConfig{
		NumServers: 1,
		NumClients: 0,
		BuildOpts: &libcluster.BuildOptions{
			Datacenter: "dc1",
		},
	}, serverHCL, "")

	agent := cluster.Agents[0]
	return &env{
		addr:  utils.HostPort(agent.GetAPIClientConfig().Address),
		admin: agent.GetClient(),
	}
}
