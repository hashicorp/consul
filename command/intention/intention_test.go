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

func TestHelpContainsGetExample(t *testing.T) {
	t.Parallel()
	help := New().Help()
	if !strings.Contains(help, "consul intention get -h") {
		t.Fatalf("help text missing get subcommand example")
	}
}
