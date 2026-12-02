// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package observability

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil/retry"
	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
)

// env is a single server datacenter whose observability features are tested.
type env struct {
	// admin is a client to the server. It holds the management token when ACLs
	// are enabled.
	admin *api.Client
	// mgmtToken is empty when ACLs are disabled.
	mgmtToken string
	// addr is the host:port of the server's HTTP port as seen by the test.
	addr string

	tokenClient func(t *testing.T, token string) *api.Client
	// shell runs a shell script next to the server, with the consul binary on
	// the path and pointing at the server, authenticated with token if it is
	// not empty. It returns the combined output and the exit code.
	shell func(t *testing.T, token, script string) (string, int)
}

func eventually(t *testing.T, check func(r *retry.R)) {
	t.Helper()
	retry.RunWith(libcluster.LongFailer(), t, check)
}

// get makes an HTTP request to the server's API and returns the status, the
// response headers and the body.
func (e *env) get(t retry.TestingTB, token, path string) (int, http.Header, string) {
	req, err := http.NewRequest(http.MethodGet, "http://"+e.addr+path, nil)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("X-Consul-Token", token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, string(body)
}

// lines splits command output into its non-empty lines.
func lines(out string) []string {
	var res []string
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			res = append(res, l)
		}
	}
	return res
}
