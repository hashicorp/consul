// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package event

import (
	"strings"
	"testing"

	"github.com/hashicorp/consul/agent"
	"github.com/mitchellh/cli"
)

func TestEventCommand_DatacenterFlag(t *testing.T) {
	t.Parallel()
	cmd := New(nil)
	args := []string{"-datacenter=dc2", "-name=test-event"}
	if err := cmd.flags.Parse(args); err != nil {
		t.Fatalf("unexpected error parsing flags: %v", err)
	}
}

func TestEventCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(nil).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestEventCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a1 := agent.NewTestAgent(t, ``)
	defer a1.Shutdown()

	ui := cli.NewMockUi()
	cmd := New(ui)
	args := []string{"-http-addr=" + a1.HTTPAddr(), "-name=cmd"}

	code := cmd.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	if !strings.Contains(ui.OutputWriter.String(), "Event ID: ") {
		t.Fatalf("bad: %#v", ui.OutputWriter.String())
	}
}
