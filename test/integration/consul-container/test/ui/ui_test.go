// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package ui

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestUI_Disabled verifies that the web UI is off by default, while the
// endpoints that it uses stay available to other clients.
func TestUI_Disabled(t *testing.T) {
	e := newEnv(t, "")

	require.Equal(t, http.StatusNotFound, e.get(t, "/ui/").status)
	require.Equal(t, http.StatusOK, e.get(t, "/v1/internal/ui/services").status)

	res := e.get(t, "/v1/internal/ui/metrics-proxy/api/v1/query")
	require.Equal(t, http.StatusNotFound, res.status)
	require.Contains(t, res.body, "UI is not enabled")
}

// TestUI_Enabled verifies that an agent with ui_config.enabled serves the
// single page application and its assets.
func TestUI_Enabled(t *testing.T) {
	e := newEnv(t, `ui_config { enabled = true }`)

	t.Run("the root redirects to the UI", func(t *testing.T) {
		res := e.get(t, "/")
		require.Equal(t, http.StatusMovedPermanently, res.status)
		require.Equal(t, "/ui/", res.header.Get("Location"))
	})

	var index response
	t.Run("the UI is served with its security headers", func(t *testing.T) {
		index = e.get(t, "/ui/")
		require.Equal(t, http.StatusOK, index.status)
		require.Contains(t, index.header.Get("Content-Type"), "text/html")
		require.Contains(t, index.body, "<title>Consul by HashiCorp</title>")
		require.Contains(t, index.body, `name="consul-ui/config/environment"`)

		require.Equal(t, "DENY", index.header.Get("X-Frame-Options"))
		csp := index.header.Get("Content-Security-Policy")
		require.Contains(t, csp, "default-src 'self'")
		require.Contains(t, csp, "frame-ancestors 'none'")
	})

	t.Run("the assets the page refers to are served", func(t *testing.T) {
		scripts := regexp.MustCompile(`src="(/ui/assets/[^"]+\.js)"`).FindAllStringSubmatch(index.body, -1)
		require.NotEmpty(t, scripts, "the page loads scripts")

		for _, m := range scripts[:min(len(scripts), 3)] {
			res := e.get(t, m[1])
			require.Equal(t, http.StatusOK, res.status, m[1])
			require.Contains(t, res.header.Get("Content-Type"), "javascript", m[1])
			require.NotEmpty(t, res.body, m[1])
			require.False(t, strings.HasPrefix(strings.TrimSpace(res.body), "<!DOCTYPE"), "%s must not be the page itself", m[1])
		}
	})

	t.Run("application routes are served by the page", func(t *testing.T) {
		res := e.get(t, "/ui/dc1/services")
		require.Equal(t, http.StatusOK, res.status)
		require.Contains(t, res.body, "<title>Consul by HashiCorp</title>")
	})
}

// TestUI_ContentPath verifies that ui_config.content_path moves the UI.
func TestUI_ContentPath(t *testing.T) {
	e := newEnv(t, `ui_config {
  enabled = true
  content_path = "/consul-ui/"
}`)

	moved := e.get(t, "/consul-ui/")
	require.Equal(t, http.StatusOK, moved.status)
	require.Contains(t, moved.body, "<title>Consul by HashiCorp</title>")

	require.Equal(t, http.StatusNotFound, e.get(t, "/ui/").status, "the default location is no longer served")
}
