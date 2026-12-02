// Copyright IBM Corp. 2024, 2026
// SPDX-License-Identifier: BUSL-1.1

package set

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/consul/api"
	"github.com/hashicorp/consul/testrpc"

	"github.com/hashicorp/consul/agent"
	"github.com/hashicorp/consul/agent/structs"
	"github.com/mitchellh/cli"
)

func TestOperatorAutopilotSetConfigCommand_noTabs(t *testing.T) {
	t.Parallel()
	if strings.ContainsRune(New(cli.NewMockUi()).Help(), '\t') {
		t.Fatal("help has tabs")
	}
}

func TestOperatorAutopilotSetConfigCommand_boolFlagWithSeparateValue(t *testing.T) {
	var updated []byte
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/operator/autopilot/configuration", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			conf := api.AutopilotConfiguration{
				CleanupDeadServers:      true,
				LastContactThreshold:    api.NewReadableDuration(200 * time.Millisecond),
				ServerStabilizationTime: api.NewReadableDuration(10 * time.Second),
			}
			if err := json.NewEncoder(w).Encode(conf); err != nil {
				t.Errorf("failed to encode config: %v", err)
			}
			return
		}
		var err error
		updated, err = io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("failed to read request body: %v", err)
		}
		fmt.Fprint(w, "true")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ui := cli.NewMockUi()
	c := New(ui)
	code := c.Run([]string{"-http-addr=" + srv.URL, "-cleanup-dead-servers", "false"})
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}

	var sent api.AutopilotConfiguration
	if err := json.Unmarshal(updated, &sent); err != nil {
		t.Fatalf("failed to decode update: %v", err)
	}
	if sent.CleanupDeadServers {
		t.Fatal("expected -cleanup-dead-servers false to disable cleanup")
	}
}

func TestOperatorAutopilotSetConfigCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("too slow for testing.Short")
	}

	t.Parallel()
	a := agent.NewTestAgent(t, ``)
	defer a.Shutdown()
	testrpc.WaitForTestAgent(t, a.RPC, "dc1")

	ui := cli.NewMockUi()
	c := New(ui)
	args := []string{
		"-http-addr=" + a.HTTPAddr(),
		"-cleanup-dead-servers=false",
		"-max-trailing-logs=99",
		"-last-contact-threshold=123ms",
		"-server-stabilization-time=123ms",
		"-min-quorum=3",
	}

	code := c.Run(args)
	if code != 0 {
		t.Fatalf("bad: %d. %#v", code, ui.ErrorWriter.String())
	}
	output := strings.TrimSpace(ui.OutputWriter.String())
	if !strings.Contains(output, "Configuration updated") {
		t.Fatalf("bad: %s", output)
	}

	req := structs.DCSpecificRequest{
		Datacenter: "dc1",
	}
	var reply structs.AutopilotConfig
	if err := a.RPC(context.Background(), "Operator.AutopilotGetConfiguration", &req, &reply); err != nil {
		t.Fatalf("err: %v", err)
	}

	if reply.CleanupDeadServers {
		t.Fatalf("bad: %#v", reply)
	}
	if reply.MaxTrailingLogs != 99 {
		t.Fatalf("bad: %#v", reply)
	}
	if reply.LastContactThreshold != 123*time.Millisecond {
		t.Fatalf("bad: %#v", reply)
	}
	if reply.ServerStabilizationTime != 123*time.Millisecond {
		t.Fatalf("bad: %#v", reply)
	}
	if reply.MinQuorum != 3 {
		t.Fatalf("bad: %#v", reply)
	}
}
