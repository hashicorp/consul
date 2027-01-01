// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package peerstream

import (
	"github.com/hashicorp/go-memdb"

	"github.com/hashicorp/consul/agent/featuregate"
)

// peeringSubsetsEnabled reports whether exported subsets may be advertised. It
// adds the gate's watch to ws so the query re-runs when the gate changes.
func (m *subscriptionManager) peeringSubsetsEnabled(ws memdb.WatchSet) bool {
	gates := m.config.FeatureGates
	if gates == nil {
		return false
	}
	ws.Add(gates.Watch())
	return gates.Enabled(featuregate.PeeringSubsetFailover)
}
