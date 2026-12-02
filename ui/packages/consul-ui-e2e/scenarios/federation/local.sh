#!/usr/bin/env bash
# Copyright IBM Corp. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1

# Local-binary runner (RUNTIME=local): two dev agents on loopback, one per
# datacenter, joined over the WAN.
#
#   node-primary  dc1  HTTP :8500  serf WAN :8302   (what Playwright/ember talk to)
#   node-dc2      dc2  HTTP :8510  serf WAN :8312   (joins dc1's WAN pool)
#
# The scenario CLI runs seed.ts separately, so this only manages the agents.
set -euo pipefail

CONSUL_BIN="${CONSUL_BIN:-consul}"
RUN_DIR="${RUN_DIR:-$(cd "$(dirname "$0")" && pwd)/.run}"
PRIMARY_PID_FILE="$RUN_DIR/agent.pid"
DC2_PID_FILE="$RUN_DIR/dc2.pid"

wait_leader() {
  local label="$1" port="$2" tries=30
  for ((i = 0; i < tries; i++)); do
    # A server with no leader yet answers 200 with `""`, so require a non-empty address.
    curl -sf "http://127.0.0.1:${port}/v1/status/leader" | grep -q '"[^"]' && return 0
    sleep 1
  done
  echo "$label did not elect a leader in time (checked :$port)"; exit 1
}

stop_pid_file() {
  local pid_file="$1" label="$2"
  if [[ -f "$pid_file" ]] && kill -0 "$(cat "$pid_file")" 2>/dev/null; then
    local pid; pid="$(cat "$pid_file")"
    kill "$pid"
    for ((i = 0; i < 20; i++)); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.5
    done
    kill -0 "$pid" 2>/dev/null && kill -9 "$pid" 2>/dev/null
    echo "stopped $label ($pid)"
  fi
  rm -f "$pid_file"
}

up() {
  mkdir -p "$RUN_DIR"
  command -v "$CONSUL_BIN" >/dev/null || { echo "consul binary not found (set CONSUL_BIN)"; exit 1; }
  down || true

  "$CONSUL_BIN" agent -dev -node node-primary -datacenter dc1 -bind 127.0.0.1 -client 127.0.0.1 -dns-port=-1 \
    > "$RUN_DIR/agent.log" 2>&1 &
  echo $! > "$PRIMARY_PID_FILE"

  "$CONSUL_BIN" agent -dev -node node-dc2 -datacenter dc2 -bind 127.0.0.1 -client 127.0.0.1 -dns-port=-1 \
    -http-port=8510 -grpc-port=-1 -grpc-tls-port=-1 \
    -server-port=8310 -serf-lan-port=8311 -serf-wan-port=8312 \
    -retry-join-wan=127.0.0.1:8302 \
    > "$RUN_DIR/dc2.log" 2>&1 &
  echo $! > "$DC2_PID_FILE"

  wait_leader "node-primary" 8500
  wait_leader "node-dc2" 8510
  echo "consul dev agents started — dc1 PID $(cat "$PRIMARY_PID_FILE"), dc2 PID $(cat "$DC2_PID_FILE") — logs in $RUN_DIR"
}

down() {
  stop_pid_file "$PRIMARY_PID_FILE" "node-primary"
  stop_pid_file "$DC2_PID_FILE" "node-dc2"
}

case "${1:-up}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 {up|down}"; exit 1 ;;
esac
