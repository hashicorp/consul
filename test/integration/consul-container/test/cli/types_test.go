// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package cli

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/sdk/testutil/retry"
	libcluster "github.com/hashicorp/consul/test/integration/consul-container/libs/cluster"
)

// env is a one server datacenter that the CLI is run against.
type env struct {
	admin *api.Client
	// shell runs a shell script next to the server, with the consul binary on
	// the path and pointing at the server. It returns the combined output and
	// the exit code.
	shell func(t *testing.T, script string) (string, int)
}

func eventually(t *testing.T, check func(r *retry.R)) {
	t.Helper()
	retry.RunWith(libcluster.LongFailer(), t, check)
}

// run runs `consul <args>` and requires it to succeed.
func (e *env) run(t *testing.T, args string) string {
	t.Helper()
	out, code := e.shell(t, "consul "+args)
	require.Equal(t, 0, code, "consul %s: %s", args, out)
	return out
}

// fail runs `consul <args>` and requires it to fail.
func (e *env) fail(t *testing.T, args string) string {
	t.Helper()
	out, code := e.shell(t, "consul "+args)
	require.NotEqual(t, 0, code, "consul %s unexpectedly succeeded: %s", args, out)
	return out
}

var dirs atomic.Int64

// workDir creates a scratch directory next to the server and returns its path.
func (e *env) workDir(t *testing.T) string {
	t.Helper()
	dir := fmt.Sprintf("/tmp/ctia-cli-%d", dirs.Add(1))
	out, code := e.shell(t, "rm -rf "+dir+" && mkdir -p "+dir)
	require.Equal(t, 0, code, out)
	t.Cleanup(func() { e.shell(t, "rm -rf "+dir) })
	return dir
}

// writeFile creates a file with content, which must not contain single quotes.
func (e *env) writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NotContains(t, content, "'")
	out, code := e.shell(t, fmt.Sprintf("printf '%%s' '%s' > %s", content, path))
	require.Equal(t, 0, code, out)
}

// fields returns the whitespace separated fields of each line of out.
func fields(out string) [][]string {
	var rows [][]string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			rows = append(rows, f)
		}
	}
	return rows
}
