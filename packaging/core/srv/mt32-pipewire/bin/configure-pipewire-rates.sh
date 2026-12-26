#!/usr/bin/env bash
# ==============================================================================
# mt32-pipewire PipeWire clock rate configurator
# - 기존 기기의 사용자/시스템 PipeWire 설정을 읽어 샘플레이트·min-quantum을 병합 생성
# - 단독 환경: default.clock.rate=48000, allowed-rates=[ 44100 48000 ], min-quantum=128
# - 공존 환경(예: music-dashboard): 기존 고해상도 allowed-rates 및 기본 rate 자동 보존
# ==============================================================================
set -euo pipefail

MANAGED_MARKER="# Managed by mt32-pipewire-core"
TARGET_USER=""
FORCE=0

while [ $# -gt 0 ]; do
  case "$1" in
    --force) FORCE=1 ;;
    -h|--help)
      echo "사용법: $0 [TARGET_USER] [--force]"
      exit 0
      ;;
    *)
      TARGET_USER="$1"
      ;;
  esac
  shift
done

PW_OUT_FILE="${PW_OUT_FILE:-/etc/pipewire/pipewire.conf.d/10-mt32-pipewire.conf}"
PW_SYS_CONF_DIR="${PW_SYS_CONF_DIR:-/etc/pipewire/pipewire.conf.d}"
PW_USER_CONF_DIR="${PW_USER_CONF_DIR:-}"

if [ -z "$PW_USER_CONF_DIR" ] && [ -n "$TARGET_USER" ] && [ "$TARGET_USER" != "root" ]; then
  USER_HOME=""
  if command -v getent >/dev/null 2>&1; then
    USER_HOME="$(getent passwd "$TARGET_USER" 2>/dev/null | cut -d: -f6 || true)"
  fi
  if [ -z "$USER_HOME" ] && [ -f /etc/passwd ]; then
    USER_HOME="$(awk -F: -v u="$TARGET_USER" '$1==u{print $6; exit}' /etc/passwd 2>/dev/null || true)"
  fi
  if [ -n "$USER_HOME" ]; then
    PW_USER_CONF_DIR="${USER_HOME}/.config/pipewire/pipewire.conf.d"
  fi
fi

# 사용자가 직접 교체한(마커 없는) 파일은 --force 없이는 덮어쓰지 않음
if [ "$FORCE" -eq 0 ] && [ -f "$PW_OUT_FILE" ]; then
  if ! grep -qF "$MANAGED_MARKER" "$PW_OUT_FILE" 2>/dev/null; then
    exit 0
  fi
fi

OUT_BASENAME="$(basename "$PW_OUT_FILE")"
USER_RATE=""
SYS_RATE=""
MIN_QUANTUM=128
RATES_RAW="$(printf '44100\n48000\n')"

parse_conf_file() {
  local scope="$1"
  local file="$2"

  local parsed_rate parsed_quantum parsed_rates
  parsed_rate="$(awk '
    {
      sub(/#.*$/, "")
      if (match($0, /default\.clock\.rate[ \t]*=[ \t]*[0-9]+/)) {
        s = substr($0, RSTART, RLENGTH)
        sub(/^.*=[ \t]*/, "", s)
        val = s
      }
    }
    END { if (val != "") print val }
  ' "$file" 2>/dev/null || true)"

  if [ -n "$parsed_rate" ]; then
    case "$parsed_rate" in
      *[!0-9]*) ;;
      *)
        if [ "$scope" = "user" ]; then
          USER_RATE="$parsed_rate"
        elif [ -z "$SYS_RATE" ]; then
          SYS_RATE="$parsed_rate"
        fi
        RATES_RAW="${RATES_RAW}"$'\n'"${parsed_rate}"
        ;;
    esac
  fi

  parsed_rates="$(awk '
    {
      line = $0
      sub(/#.*$/, "", line)
      if (line ~ /default\.clock\.allowed-rates[ \t]*=/) {
        in_arr = 1
        sub(/^.*=[ \t]*/, "", line)
      }
      if (in_arr) {
        if (index(line, "[") > 0) {
          sub(/^[^\[]*\[/, "", line)
        }
        chunk = line
        if (index(chunk, "]") > 0) {
          sub(/\].*$/, "", chunk)
          in_arr = 0
        }
        gsub(/,/, " ", chunk)
        n = split(chunk, arr, /[ \t]+/)
        for (i = 1; i <= n; i++) {
          if (arr[i] ~ /^[0-9]+$/) print arr[i]
        }
      }
    }
  ' "$file" 2>/dev/null || true)"

  if [ -n "$parsed_rates" ]; then
    RATES_RAW="${RATES_RAW}"$'\n'"${parsed_rates}"
  fi

  parsed_quantum="$(awk '
    {
      sub(/#.*$/, "")
      if (match($0, /default\.clock\.min-quantum[ \t]*=[ \t]*[0-9]+/)) {
        s = substr($0, RSTART, RLENGTH)
        sub(/^.*=[ \t]*/, "", s)
        print s
      }
    }
  ' "$file" 2>/dev/null || true)"

  if [ -n "$parsed_quantum" ]; then
    local q
    while IFS= read -r q; do
      [ -z "$q" ] && continue
      case "$q" in
        *[!0-9]*) continue ;;
      esac
      if [ "$q" -gt 0 ] && [ "$q" -lt "$MIN_QUANTUM" ]; then
        MIN_QUANTUM="$q"
      fi
    done <<< "$parsed_quantum"
  fi
}

if [ -n "$PW_SYS_CONF_DIR" ] && [ -d "$PW_SYS_CONF_DIR" ]; then
  for f in "$PW_SYS_CONF_DIR"/*.conf; do
    [ -f "$f" ] || continue
    [ "$(basename "$f")" = "$OUT_BASENAME" ] && continue
    parse_conf_file "sys" "$f"
  done
fi

if [ -n "$PW_USER_CONF_DIR" ] && [ -d "$PW_USER_CONF_DIR" ]; then
  for f in "$PW_USER_CONF_DIR"/*.conf; do
    [ -f "$f" ] || continue
    [ "$(basename "$f")" = "$OUT_BASENAME" ] && continue
    parse_conf_file "user" "$f"
  done
fi

FINAL_RATE="48000"
if [ -n "$USER_RATE" ]; then
  FINAL_RATE="$USER_RATE"
elif [ -n "$SYS_RATE" ]; then
  FINAL_RATE="$SYS_RATE"
fi

ALLOWED_RATES="$(printf '%s\n' "$RATES_RAW" | awk '/^[0-9]+$/ && $1 > 0' | sort -nu | tr '\n' ' ' | sed 's/[[:space:]]*$//')"

OUT_DIR="$(dirname "$PW_OUT_FILE")"
mkdir -p "$OUT_DIR"
TMP_FILE="${PW_OUT_FILE}.tmp.$$"
cat <<EOF > "$TMP_FILE"
${MANAGED_MARKER} (auto-merged with host PipeWire settings)
context.properties = {
    default.clock.rate          = ${FINAL_RATE}
    default.clock.allowed-rates = [ ${ALLOWED_RATES} ]
    default.clock.min-quantum   = ${MIN_QUANTUM}
}
EOF
chmod 644 "$TMP_FILE"
mv -f "$TMP_FILE" "$PW_OUT_FILE"
