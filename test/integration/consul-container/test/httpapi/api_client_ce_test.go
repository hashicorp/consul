// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

//go:build !consulent

package httpapi

import (
	"net/http"
	"testing"

	"github.com/hashicorp/consul/api"
)

// TestAPIClient_EnterpriseOptions verifies that Consul CE refuses the query
// options that only exist in Enterprise, rather than ignoring them.
func TestAPIClient_EnterpriseOptions(t *testing.T) {
	e := newEnv(t, "")
	c := e.admin

	_, _, err := c.Catalog().Services(&api.QueryOptions{Namespace: "team-a"})
	requireStatus(t, err, http.StatusBadRequest, "Namespaces are a Consul Enterprise feature")

	_, _, err = c.Catalog().Services(&api.QueryOptions{Partition: "team-a"})
	requireStatus(t, err, http.StatusBadRequest, "Partitions are a Consul Enterprise feature")
}
