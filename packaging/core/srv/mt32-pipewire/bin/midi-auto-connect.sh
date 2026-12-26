#!/usr/bin/env bash
set -uo pipefail

trap 'exit 0' INT TERM

POLL_INTERVAL="${POLL_INTERVAL:-2}"

connect_once() {
  local synth_clients synth_list hw_ports synth src

  synth_clients="$(aconnect -o -l 2>/dev/null | awk '
    /^client [0-9]+:/ && ($0 ~ /(MT-32|FLUID Synth)/) {
      sub(/:/, "", $2)
      print $2
    }
  ' || true)"

  if [ -z "$synth_clients" ]; then
    return 0
  fi

  synth_list="$(printf '%s' "$synth_clients" | tr '\n' ' ')"

  hw_ports="$(aconnect -i -l 2>/dev/null | awk -v synths="$synth_list" '
    BEGIN {
      n = split(synths, arr, " ")
      for (i = 1; i <= n; i++) {
        if (arr[i] != "") synth_map[arr[i]] = 1
      }
    }
    /^client [0-9]+:/ {
      split($2, a, ":")
      client = a[1]
      is_excluded = ($0 ~ /(MT-32|FLUID Synth|PipeWire|aseqdump)/) || (client in synth_map)
      next
    }
    (client + 0 == 14 || client + 0 >= 16) && !is_excluded && /^[ \t]+[0-9]+[ \t]+/ {
      print client ":" $1
    }
  ' || true)"

  if [ -z "$hw_ports" ]; then
    return 0
  fi

  while IFS= read -r synth; do
    [ -z "$synth" ] && continue
    while IFS= read -r src; do
      [ -z "$src" ] && continue
      aconnect "$src" "${synth}:0" 2>/dev/null || true
    done <<< "$hw_ports"
  done <<< "$synth_clients"
}

if [ "${1:-}" = "--once" ]; then
  connect_once
  exit 0
fi

while true; do
  connect_once
  sleep "$POLL_INTERVAL"
done
