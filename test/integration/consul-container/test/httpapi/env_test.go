// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package httpapi

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
	libtopology "github.com/hashicorp/consul/test/integration/consul-container/libs/topology"
	"github.com/hashicorp/consul/test/integration/consul-container/libs/utils"
)

// newEnv starts a one server datacenter with the given server configuration.
// The harness gives the server an HTTPS listener next to the HTTP one.
func newEnv(t *testing.T, serverHCL string) *env {
	t.Helper()

	cluster, _, _ := libtopology.NewClusterWithConfig(t, &libtopology.ClusterConfig{
		NumServers: 1,
		NumClients: 0,
		BuildOpts: &libcluster.BuildOptions{
			Datacenter:           "dc1",
			InjectAutoEncryption: true,
		},
	}, serverHCL, "")

	agent := cluster.Agents[0]
	pod := agent.GetPod()
	host, err := pod.Host(context.Background())
	require.NoError(t, err)
	httpsPort, err := pod.MappedPort(context.Background(), "8501/tcp")
	require.NoError(t, err)

	return &env{
		httpAddr:  utils.HostPort(agent.GetAPIClientConfig().Address),
		httpsAddr: net.JoinHostPort(host, httpsPort.Port()),
		caPEM:     cluster.CACert,
		admin:     agent.GetClient(),
	}
}
