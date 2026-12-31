// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package intention

import (
	"strings"
	"testing"
)

func TestCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New().Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestIntentionHelpContainsGetExample(t *testing.T) {
	cmd := New()
	help := cmd.Help()
	expected := "consul intention get web db"
	if !strings.Contains(help, expected) {
		t.Errorf("help text does not contain expected get example: %q", expected)
	}
}
