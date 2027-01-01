// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package consul

import (
	"fmt"

	"github.com/hashicorp/consul/agent/featuregate"
	"github.com/hashicorp/consul/agent/structs"
)

// checkPeeringSubsetGate rejects a config entry that sets fields reserved for
// the peering-subset-failover feature while that feature gate is disabled.
func (c *ConfigEntry) checkPeeringSubsetGate(entry structs.ConfigEntry) error {
	gated, ok := entry.(structs.PeeringSubsetConfigEntry)
	if !ok || !gated.UsesPeeringSubsets() {
		return nil
	}
	if c.srv.featureGateStore.Enabled(featuregate.PeeringSubsetFailover) {
		return nil
	}
	return fmt.Errorf("%s config entry uses peering subsets, which requires the %q feature gate to be enabled",
		entry.GetKind(), featuregate.PeeringSubsetFailover)
}
