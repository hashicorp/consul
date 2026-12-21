// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package structs

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCheckType_Validate_NegativeThresholds(t *testing.T) {
	base := func() *CheckType {
		return &CheckType{
			HTTP:     "http://localhost:8080/health",
			Interval: 10 * time.Second,
		}
	}

	cases := []struct {
		name   string
		mutate func(*CheckType)
	}{
		{"negative success_before_passing", func(c *CheckType) { c.SuccessBeforePassing = -1 }},
		{"negative failures_before_warning", func(c *CheckType) { c.FailuresBeforeWarning = -1 }},
		{"negative failures_before_critical", func(c *CheckType) {
			// Warning must also be negative here, otherwise the existing
			// warning > critical check catches this incidentally.
			c.FailuresBeforeWarning = -2
			c.FailuresBeforeCritical = -1
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := base()
			tc.mutate(c)
			require.Error(t, c.Validate())
		})
	}

	// Zero (unset, immediate transition) and positive thresholds stay valid.
	require.NoError(t, base().Validate())
	c := base()
	c.SuccessBeforePassing = 2
	c.FailuresBeforeWarning = 1
	c.FailuresBeforeCritical = 3
	require.NoError(t, c.Validate())
}
