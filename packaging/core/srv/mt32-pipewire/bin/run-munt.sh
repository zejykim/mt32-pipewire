#!/usr/bin/env bash
set -euo pipefail

[ -f /etc/mt32-pipewire/munt.env ] && source /etc/mt32-pipewire/munt.env

ROM_SRC_DIR="${MT32_ROM_DIR:-/var/lib/munt/roms}"
ROM_STAGE_DIR="${MT32_ROM_STAGE_DIR:-${XDG_RUNTIME_DIR:-/tmp}/mt32-pipewire-roms}"
STATE_FILE="${MT32_STATE_FILE:-${XDG_CONFIG_HOME:-$HOME/.config}/mt32-pipewire/state.env}"
MT32_ALSA_DEVICE="${MT32_ALSA_DEVICE:-pipewire}"
MT32_ROM_SEARCH="${MT32_ROM_SEARCH:-0}"
MT32_EXTRA_OPTS="${MT32_EXTRA_OPTS:-}"
STAGE_ONLY=0

if [ "${1:-}" = "--stage-only" ]; then
  STAGE_ONLY=1
fi

load_rom_set() {
  local val=""
  if [ -n "${MT32_ROM_SET:-}" ]; then
    val="$MT32_ROM_SET"
  elif [ -f "$STATE_FILE" ]; then
    val="$(sed -n 's/^ROM_SET=\([a-z0-9_]*\)[[:space:]]*$/\1/p' "$STATE_FILE" | head -n1 || true)"
  fi
  case "$val" in
    cm32l|mt32_old|mt32_new|auto) printf '%s\n' "$val" ;;
    *) printf 'auto\n' ;;
  esac
}

file_sha1() {
  local f="$1"
  if command -v sha1sum >/dev/null 2>&1; then
    sha1sum "$f" 2>/dev/null | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 1 "$f" 2>/dev/null | awk '{print $1}'
  else
    return 1
  fi
}

file_size() {
  local f="$1"
  wc -c < "$f" 2>/dev/null | tr -d '[:space:]'
}

cm32l_ctrl_prio() {
  case "$1" in
    a439fbb390da38cada95a7cbb1d6ca199cd66ef8) echo 1 ;; # CM-32L v1.02
    73683d585cd6948cc19547942ca0e14a0319456d) echo 2 ;; # CM-32L v1.00
    dc1c5b1b90a4646d00f7daf3679733c7badc7077) echo 3 ;; # CM-32LN v1.00
    *) echo 99 ;;
  esac
}

mt32_old_ctrl_prio() {
  case "$1" in
    b083518fffb7f66b03c23b7eb4f868e62dc5a987) echo 1 ;; # MT-32 v1.07
    a553481f4e2794c10cfe597fef154eef0d8257de) echo 2 ;; # MT-32 v1.06
    e17a3a6d265bf1fa150312061134293d2b58288c) echo 3 ;; # MT-32 v1.05
    5a5cb5a77d7d55ee69657c2f870416daed52dea7) echo 4 ;; # MT-32 v1.04
    7b8c2a5ddb42fd0732e2f22b3340dcf5360edf92) echo 5 ;; # MT-32 Blue Ridge
    *) echo 99 ;;
  esac
}

mt32_new_ctrl_prio() {
  case "$1" in
    47b52adefedaec475c925e54340e37673c11707c) echo 1 ;; # MT-32 v2.07
    2869cf4c235d671668cfcb62415e2ce8323ad4ed) echo 2 ;; # MT-32 v2.06
    2c16432b6c73dd2a3947cba950a0f4c19d6180eb) echo 3 ;; # MT-32 v2.04
    *) echo 99 ;;
  esac
}

find_rom_by_name() {
  local exact="$1"
  shift
  local f

  if [ -n "$exact" ] && [ -f "$ROM_SRC_DIR/$exact" ]; then
    printf '%s\n' "$ROM_SRC_DIR/$exact"
    return 0
  fi

  for pat in "$@"; do
    f="$(find "$ROM_SRC_DIR" -maxdepth 1 \( -type f -o -type l \) -iname "$pat" 2>/dev/null | sort | head -n1 || true)"
    if [ -n "$f" ]; then
      printf '%s\n' "$f"
      return 0
    fi
  done
  return 1
}

if [ ! -d "$ROM_SRC_DIR" ]; then
  echo "[run-munt] ROM 디렉터리가 없습니다: $ROM_SRC_DIR" >&2
  exit 1
fi

CM32L_CTRL=""
CM32L_CTRL_PRIO=99
CM32L_PCM=""
MT32_OLD_CTRL=""
MT32_OLD_CTRL_PRIO=99
MT32_NEW_CTRL=""
MT32_NEW_CTRL_PRIO=99
MT32_PCM=""

# 1) mt32-pi와 동일하게 파일명·확장자 무관 SHA-1 해시로 먼저 판별
while IFS= read -r f; do
  [ -z "$f" ] && continue
  base="$(basename "$f")"
  case "$base" in
    .*|*.txt|*.TXT|*.md|*.MD) continue ;;
  esac
  sz="$(file_size "$f" || echo 0)"
  case "$sz" in
    ''|*[!0-9]*) continue ;;
  esac
  if [ "$sz" -lt 32768 ] || [ "$sz" -gt 4194304 ]; then
    continue
  fi
  sum="$(file_sha1 "$f" || true)"
  [ -z "$sum" ] && continue

  p="$(cm32l_ctrl_prio "$sum")"
  if [ "$p" -lt "$CM32L_CTRL_PRIO" ]; then
    CM32L_CTRL="$f"
    CM32L_CTRL_PRIO="$p"
    continue
  fi

  if [ "$sum" = "289cc298ad532b702461bfc738009d9ebe8025ea" ] && [ -z "$CM32L_PCM" ]; then
    CM32L_PCM="$f"
    continue
  fi

  p="$(mt32_old_ctrl_prio "$sum")"
  if [ "$p" -lt "$MT32_OLD_CTRL_PRIO" ]; then
    MT32_OLD_CTRL="$f"
    MT32_OLD_CTRL_PRIO="$p"
    continue
  fi

  p="$(mt32_new_ctrl_prio "$sum")"
  if [ "$p" -lt "$MT32_NEW_CTRL_PRIO" ]; then
    MT32_NEW_CTRL="$f"
    MT32_NEW_CTRL_PRIO="$p"
    continue
  fi

  if [ "$sum" = "f6b1eebc4b2d200ec6d3d21d51325d5b48c60252" ] && [ -z "$MT32_PCM" ]; then
    MT32_PCM="$f"
    continue
  fi
done < <(find "$ROM_SRC_DIR" -maxdepth 1 \( -type f -o -type l \) 2>/dev/null | sort)

# 2) SHA-1으로 채워지지 않은 슬롯은 파일명 패턴으로 폴백 (커스텀/패치 ROM 호환)
[ -z "$CM32L_CTRL" ]    && CM32L_CTRL="$(find_rom_by_name "CM32L_CONTROL.ROM" "*cm32l*control*.rom" "*cm32l*ctrl*.rom" "*ctrl*cm32l*.rom" || true)"
[ -z "$CM32L_PCM" ]     && CM32L_PCM="$(find_rom_by_name "CM32L_PCM.ROM" "*cm32l*pcm*.rom" "*pcm*cm32l*.rom" || true)"
[ -z "$MT32_PCM" ]      && MT32_PCM="$(find_rom_by_name "MT32_PCM.ROM" "*mt32*pcm*.rom" "*pcm*mt32*.rom" || true)"
[ -z "$MT32_NEW_CTRL" ] && MT32_NEW_CTRL="$(find_rom_by_name "" "*mt32*2_0*.rom" "*mt32*2.0*.rom" "*mt32*new*.rom" || true)"
[ -z "$MT32_OLD_CTRL" ] && MT32_OLD_CTRL="$(find_rom_by_name "MT32_CONTROL.ROM" "*mt32*1_0*.rom" "*mt32*1.0*.rom" "*mt32*old*.rom" "*mt32*control*.rom" "*mt32*ctrl*.rom" "*ctrl*mt32*.rom" || true)"

if [ -n "$MT32_NEW_CTRL" ] && [ "$MT32_OLD_CTRL" = "$MT32_NEW_CTRL" ]; then
  MT32_OLD_CTRL=""
fi

HAS_CM32L=0
HAS_MT32_OLD=0
HAS_MT32_NEW=0
[ -n "$CM32L_CTRL" ]    && [ -n "$CM32L_PCM" ] && HAS_CM32L=1
[ -n "$MT32_OLD_CTRL" ] && [ -n "$MT32_PCM" ]  && HAS_MT32_OLD=1
[ -n "$MT32_NEW_CTRL" ] && [ -n "$MT32_PCM" ]  && HAS_MT32_NEW=1

if [ "$HAS_CM32L" -eq 0 ] && [ "$HAS_MT32_OLD" -eq 0 ] && [ "$HAS_MT32_NEW" -eq 0 ]; then
  echo "[run-munt] 유효한 MT-32/CM-32L ROM 쌍(control + pcm)을 찾을 수 없습니다: $ROM_SRC_DIR" >&2
  echo "           파일명/확장자는 무관하며, SHA-1 해시 또는 .rom 파일명으로 자동 인식합니다." >&2
  exit 1
fi

rm -rf "$ROM_STAGE_DIR"
mkdir -p "$ROM_STAGE_DIR"

REQ_SET="$(load_rom_set)"
SEARCH_MODE="$MT32_ROM_SEARCH"

if [ "$REQ_SET" = "cm32l" ] && [ "$HAS_CM32L" -eq 1 ]; then
  ln -sfn "$CM32L_CTRL" "$ROM_STAGE_DIR/CM32L_CONTROL.ROM"
  ln -sfn "$CM32L_PCM" "$ROM_STAGE_DIR/CM32L_PCM.ROM"
  SEARCH_MODE=1
  echo "[run-munt] ROM 세트: cm32l" >&2
elif [ "$REQ_SET" = "mt32_old" ] && [ "$HAS_MT32_OLD" -eq 1 ]; then
  ln -sfn "$MT32_OLD_CTRL" "$ROM_STAGE_DIR/MT32_CONTROL.ROM"
  ln -sfn "$MT32_PCM" "$ROM_STAGE_DIR/MT32_PCM.ROM"
  SEARCH_MODE=2
  echo "[run-munt] ROM 세트: mt32_old" >&2
elif [ "$REQ_SET" = "mt32_new" ] && [ "$HAS_MT32_NEW" -eq 1 ]; then
  ln -sfn "$MT32_NEW_CTRL" "$ROM_STAGE_DIR/MT32_CONTROL.ROM"
  ln -sfn "$MT32_PCM" "$ROM_STAGE_DIR/MT32_PCM.ROM"
  SEARCH_MODE=2
  echo "[run-munt] ROM 세트: mt32_new" >&2
else
  if [ "$HAS_CM32L" -eq 1 ]; then
    ln -sfn "$CM32L_CTRL" "$ROM_STAGE_DIR/CM32L_CONTROL.ROM"
    ln -sfn "$CM32L_PCM" "$ROM_STAGE_DIR/CM32L_PCM.ROM"
  fi
  if [ "$HAS_MT32_OLD" -eq 1 ]; then
    ln -sfn "$MT32_OLD_CTRL" "$ROM_STAGE_DIR/MT32_CONTROL.ROM"
    ln -sfn "$MT32_PCM" "$ROM_STAGE_DIR/MT32_PCM.ROM"
  elif [ "$HAS_MT32_NEW" -eq 1 ]; then
    ln -sfn "$MT32_NEW_CTRL" "$ROM_STAGE_DIR/MT32_CONTROL.ROM"
    ln -sfn "$MT32_PCM" "$ROM_STAGE_DIR/MT32_PCM.ROM"
  fi
fi

if [ "$STAGE_ONLY" -eq 1 ]; then
  exit 0
fi

EXTRA_ARGS=()
if [ -n "$MT32_EXTRA_OPTS" ]; then
  read -r -a EXTRA_ARGS <<< "$MT32_EXTRA_OPTS"
fi

exec /srv/mt32-pipewire/bin/mt32d \
  -f "$ROM_STAGE_DIR" \
  -d "$MT32_ALSA_DEVICE" \
  -o "$SEARCH_MODE" \
  ${EXTRA_ARGS[@]+"${EXTRA_ARGS[@]}"}
