#!/usr/bin/env bash
set -euo pipefail

PRINT_ARGS=0
if [ "${1:-}" = "--print-args" ]; then
  PRINT_ARGS=1
fi

FLUIDSYNTH_ENV="${MT32_FLUIDSYNTH_ENV:-/etc/mt32-pipewire/fluidsynth.env}"
[ -f "$FLUIDSYNTH_ENV" ] && source "$FLUIDSYNTH_ENV"

FS_SAMPLE_RATE="${FS_SAMPLE_RATE:-44100}"
FS_PERIOD_SIZE="${FS_PERIOD_SIZE:-128}"
FS_PERIODS="${FS_PERIODS:-2}"
FS_EXTRA_OPTS="${FS_EXTRA_OPTS:-}"

SF2="${MT32_SF2_LINK:-/var/lib/fluidsynth/current.sf2}"
if [ ! -e "$SF2" ]; then
  SF2="/usr/share/sounds/sf2/FluidR3_GM.sf2"
fi

if [ ! -r "$SF2" ]; then
  echo "[run-fluidsynth] 사운드폰트 파일을 읽을 수 없습니다: $SF2" >&2
  exit 1
fi

resolve_path() {
  local target="$1"
  if readlink -f "$target" >/dev/null 2>&1; then
    readlink -f "$target"
    return 0
  fi
  local depth=0 dir base link
  while [ -L "$target" ] && [ "$depth" -lt 16 ]; do
    link="$(readlink "$target")"
    case "$link" in
      /*) target="$link" ;;
      *)
        dir="$(cd "$(dirname "$target")" && pwd -P)"
        target="${dir}/${link}"
        ;;
    esac
    depth=$((depth + 1))
  done
  dir="$(cd "$(dirname "$target")" && pwd -P)"
  base="$(basename "$target")"
  printf '%s/%s\n' "$dir" "$base"
}

trim_ws() {
  local s="$1"
  s="${s#"${s%%[![:space:]]*}"}"
  s="${s%"${s##*[![:space:]]}"}"
  printf '%s' "$s"
}

to_lower() {
  printf '%s' "$1" | tr '[:upper:]' '[:lower:]'
}

parse_bool() {
  case "$1" in
    on|true|yes|1) printf '1' ;;
    off|false|no|0) printf '0' ;;
    *) return 1 ;;
  esac
}

is_float() {
  [[ "$1" =~ ^[0-9]+(\.[0-9]+)?$ ]]
}

is_int() {
  [[ "$1" =~ ^[0-9]+$ ]]
}

parse_sf2_cfg() {
  local cfg="$1"
  local raw line key val opt bval

  while IFS= read -r raw || [ -n "$raw" ]; do
    line="${raw%$'\r'}"
    line="${line%%#*}"
    line="$(trim_ws "$line")"
    [ -z "$line" ] && continue
    case "$line" in
      \[*\]) continue ;;
    esac
    case "$line" in
      *=*) ;;
      *) continue ;;
    esac

    key="$(trim_ws "${line%%=*}")"
    val="$(trim_ws "${line#*=}")"
    key="$(to_lower "$key")"
    val="$(to_lower "$val")"
    [ -z "$key" ] && continue

    opt=""
    case "$key" in
      gain)
        if is_float "$val"; then opt="synth.gain"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      polyphony)
        if is_int "$val"; then opt="synth.polyphony"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      reverb)
        if bval="$(parse_bool "$val")"; then opt="synth.reverb.active"; val="$bval"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      reverb_damping)
        if is_float "$val"; then opt="synth.reverb.damp"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      reverb_level)
        if is_float "$val"; then opt="synth.reverb.level"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      reverb_room_size)
        if is_float "$val"; then opt="synth.reverb.room-size"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      reverb_width)
        if is_float "$val"; then opt="synth.reverb.width"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      chorus)
        if bval="$(parse_bool "$val")"; then opt="synth.chorus.active"; val="$bval"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      chorus_depth)
        if is_float "$val"; then opt="synth.chorus.depth"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      chorus_level)
        if is_float "$val"; then opt="synth.chorus.level"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      chorus_voices)
        if is_int "$val"; then opt="synth.chorus.nr"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      chorus_speed)
        if is_float "$val"; then opt="synth.chorus.speed"; else
          echo "[run-fluidsynth] 잘못된 설정 값 무시 ($key=$val)" >&2; continue
        fi
        ;;
      *)
        continue
        ;;
    esac

    CFG_ARGS+=(-o "${opt}=${val}")
  done < "$cfg"
}

if command -v fluidsynth >/dev/null 2>&1; then
  if fluidsynth -a help 2>&1 | grep -qw "pipewire"; then
    AUDIO_ARGS=(-a pipewire)
  elif fluidsynth -a help 2>&1 | grep -qw "pulseaudio"; then
    AUDIO_ARGS=(-a pulseaudio)
  else
    AUDIO_ARGS=(-a alsa -o audio.alsa.device=pipewire)
  fi
elif [ "$PRINT_ARGS" -eq 1 ]; then
  AUDIO_ARGS=(-a pipewire)
else
  AUDIO_ARGS=(-a alsa -o audio.alsa.device=pipewire)
fi

EXTRA_ARGS=()
if [ -n "$FS_EXTRA_OPTS" ]; then
  read -r -a EXTRA_ARGS <<< "$FS_EXTRA_OPTS"
fi

SF2_REAL="$(resolve_path "$SF2")"
SF2_BASE="$(basename "$SF2_REAL")"
case "$SF2_BASE" in
  *.*) SF2_NOEXT="${SF2_REAL%.*}" ;;
  *) SF2_NOEXT="$SF2_REAL" ;;
esac

CFG_FILE=""
if [ -r "${SF2_NOEXT}.cfg" ]; then
  CFG_FILE="${SF2_NOEXT}.cfg"
elif [ -r "${SF2_NOEXT}.CFG" ]; then
  CFG_FILE="${SF2_NOEXT}.CFG"
fi

CFG_ARGS=()
if [ -n "$CFG_FILE" ]; then
  parse_sf2_cfg "$CFG_FILE"
  if [ "${#CFG_ARGS[@]}" -gt 0 ]; then
    echo "[run-fluidsynth] 사운드폰트 설정 적용: $CFG_FILE" >&2
  fi
fi

ARGS=(
  "${AUDIO_ARGS[@]}"
  -m alsa_seq
  -r "$FS_SAMPLE_RATE"
  -z "$FS_PERIOD_SIZE"
  -c "$FS_PERIODS"
  -i -s
  ${EXTRA_ARGS[@]+"${EXTRA_ARGS[@]}"}
  ${CFG_ARGS[@]+"${CFG_ARGS[@]}"}
  "$SF2"
)

if [ "$PRINT_ARGS" -eq 1 ]; then
  printf '%s\n' "${ARGS[@]}"
  exit 0
fi

exec /usr/bin/fluidsynth "${ARGS[@]}"
