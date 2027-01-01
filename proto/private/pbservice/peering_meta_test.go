// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package pbservice

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul/agent/structs"
)

func TestPeeringServiceMeta_SubsetsRoundTrip(t *testing.T) {
	orig := &structs.PeeringServiceMeta{
		SNI:      []string{"web.default.default.p.external.td"},
		Protocol: "http",
		Subsets: []structs.PeeringServiceSubsetMeta{
			{Name: "v1", SNI: "v1.web.default.default.p.external.td"},
		},
	}

	var pb PeeringServiceMeta
	PeeringServiceMetaFromStructs(orig, &pb)
	require.Equal(t, "v1", pb.Subsets[0].Name)

	var back structs.PeeringServiceMeta
	PeeringServiceMetaToStructs(&pb, &back)
	require.Equal(t, *orig, back)

	sni, ok := back.SNIForSubset("v1")
	require.True(t, ok)
	require.Equal(t, "v1.web.default.default.p.external.td", sni)
	_, ok = back.SNIForSubset("v2")
	require.False(t, ok)
}
