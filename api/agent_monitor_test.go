// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestAPI_AgentMonitorStopClosesConnection checks that closing stopCh stops
// the log stream and releases the connection, even when the agent is not
// sending any more log lines.
func TestAPI_AgentMonitorStopClosesConnection(t *testing.T) {
	t.Parallel()

	disconnected := make(chan struct{}, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		// Send one log line and then stay quiet, keeping the stream open
		// the way a running agent does.
		_, _ = io.WriteString(w, "agent: first line\n")
		flusher.Flush()
		select {
		case <-r.Context().Done():
			disconnected <- struct{}{}
		case <-time.After(10 * time.Second):
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()

	config := DefaultConfig()
	config.Address = srv.URL[7:] // strip off "http://"
	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	stopCh := make(chan struct{})
	logCh, err := client.Agent().Monitor("debug", stopCh, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	select {
	case line := <-logCh:
		if line != "agent: first line" {
			t.Fatalf("unexpected log line %q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the first log line")
	}

	close(stopCh)

	// The log channel is closed promptly. This only happens if closing
	// stopCh interrupts the read that is waiting for the next line.
	select {
	case line, ok := <-logCh:
		if ok {
			t.Fatalf("unexpected log line %q after stopCh was closed", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("log channel was not closed after stopCh was closed")
	}

	// The connection is closed too, rather than the response body being
	// drained for as long as the agent keeps logging.
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("test server did not see the connection close after stopCh was closed")
	}
}

// TestAPI_AgentMonitorStreamEnd checks that the monitor reports the end of the
// stream and closes the log channel when the agent stops sending logs.
func TestAPI_AgentMonitorStreamEnd(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "agent: first line\n")
		w.(http.Flusher).Flush()
		// Returning from the handler ends the response stream.
	}))
	defer srv.Close()

	config := DefaultConfig()
	config.Address = srv.URL[7:] // strip off "http://"
	client, err := NewClient(config)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	logCh, err := client.Agent().Monitor("debug", nil, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	var lines []string
	for {
		select {
		case line, ok := <-logCh:
			if !ok {
				if len(lines) != 2 || lines[0] != "agent: first line" || lines[1] != "" {
					t.Fatalf("unexpected log lines %q", lines)
				}
				return
			}
			lines = append(lines, line)
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for the end of the stream, got %q", lines)
		}
	}
}
