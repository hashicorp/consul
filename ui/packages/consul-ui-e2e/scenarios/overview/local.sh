#!/usr/bin/env bash
# Copyright IBM Corp. 2024, 2026
# SPDX-License-Identifier: BUSL-1.1

# Local-binary runner (RUNTIME=local): three Consul servers on loopback.
# node-primary serves HTTP on the fixed :8500; server-2 and server-3 use
# :8510 and :8520. They aren't dev agents (-dev is always a single server), so
# each gets its own data dir, and the UI is enabled explicitly.
set -euo pipefail

CONSUL_BIN="${CONSUL_BIN:-consul}"
RUN_DIR="${RUN_DIR:-$(cd "$(dirname "$0")" && pwd)/.run}"
NAMES=(node-primary server-2 server-3)

# A short stabilization time lets autopilot promote the new servers to voters
# within seconds instead of the default 10s.
HCL='autopilot { server_stabilization_time = "1s" } performance { raft_multiplier = 1 }'

start() {
  local name="${NAMES[$1]}" offset=$(( $1 * 10 ))
  mkdir -p "$RUN_DIR/data-$name"
  "$CONSUL_BIN" agent -server -bootstrap-expect=3 -ui -node "$name" \
    -bind 127.0.0.1 -client 127.0.0.1 -data-dir "$RUN_DIR/data-$name" -dns-port=-1 \
    -http-port=$(( 8500 + offset )) -grpc-port=-1 -grpc-tls-port=-1 \
    -server-port=$(( 8300 + offset )) -serf-lan-port=$(( 8301 + offset )) -serf-wan-port=$(( 8302 + offset )) \
    -retry-join=127.0.0.1:8301 -retry-join=127.0.0.1:8311 -retry-join=127.0.0.1:8321 \
    -hcl "$HCL" \
    > "$RUN_DIR/$name.log" 2>&1 &
  echo $! > "$RUN_DIR/$name.pid"
}

stop() {
  local pid_file="$1"
  if [[ -f "$pid_file" ]] && kill -0 "$(cat "$pid_file")" 2>/dev/null; then
    local pid; pid="$(cat "$pid_file")"
    kill "$pid"
    for ((n = 0; n < 20; n++)); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.5
    done
    kill -0 "$pid" 2>/dev/null && kill -9 "$pid" 2>/dev/null
    echo "stopped $(basename "$pid_file" .pid) ($pid)"
  fi
  rm -f "$pid_file"
}

up() {
  mkdir -p "$RUN_DIR"
  command -v "$CONSUL_BIN" >/dev/null || { echo "consul binary not found (set CONSUL_BIN)"; exit 1; }
  down || true
  for i in 0 1 2; do start "$i"; done
  echo "consul servers started (node-primary :8500, server-2 :8510, server-3 :8520) — logs: $RUN_DIR/*.log"
}

down() {
  for name in "${NAMES[@]}"; do stop "$RUN_DIR/$name.pid"; done
  rm -rf "$RUN_DIR"/data-*
}

case "${1:-up}" in
  up) up ;;
  down) down ;;
  *) echo "usage: $0 {up|down}"; exit 1 ;;
esac
