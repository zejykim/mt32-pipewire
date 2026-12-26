#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# mt32-pipewire GitHub Releases 업데이터
# - Bash 3.2+ 호환 (macOS 로컬 테스트 지원)
# - --check [--json] : 최신 릴리즈 버전 확인
# - --status [--json]: 백그라운드 업데이트 상태 조회
# - --apply [--force]: 다운로드, SHA-256 검증, apt-get 업그레이드 및 활성 서비스 재시작
# - --apply-bg       : 분리된 백그라운드 작업으로 --apply 실행 (웹 대시보드용)
# ==============================================================================

REPO="${MT32_UPDATE_REPO:-zejykim/mt32-pipewire}"
API_URL="${MT32_UPDATE_API_URL:-https://api.github.com/repos/${REPO}/releases/latest}"
DOWNLOAD_BASE="${MT32_UPDATE_DOWNLOAD_BASE:-https://github.com/${REPO}/releases/download}"
STATUS_FILE="${MT32_UPDATE_STATUS_FILE:-/var/lib/mt32-pipewire/update-status.json}"
LOG_FILE="${MT32_UPDATE_LOG_FILE:-/var/lib/mt32-pipewire/update.log}"
LOCK_DIR="${MT32_UPDATE_LOCK_DIR:-/run/mt32-pipewire-update.lock}"
SELF_PATH="${BASH_SOURCE[0]}"
SKIP_ROOT_CHECK="${MT32_SKIP_ROOT_CHECK:-0}"

ALL_PKGS="mt32-pipewire-core mt32-pipewire-hat mt32-pipewire-web"
NON_DASH_UNITS="mt32-fluidsynth.service munt.service midi-auto-connect.service midi-panel.service uart-midi.service"

WORK_DIR=""
LOCK_HELD=0
CURRENT_VER="unknown"
TARGET_VER=""
UPDATE_SUCCEEDED=0

json_escape() {
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  s="${s//$'\n'/ }"
  s="${s//$'\r'/ }"
  s="${s//$'\t'/ }"
  printf '%s' "$s"
}

json_array_words() {
  local first=1 word
  printf '['
  for word in "$@"; do
    [ -z "$word" ] && continue
    if [ "$first" -eq 0 ]; then
      printf ','
    fi
    printf '"%s"' "$(json_escape "$word")"
    first=0
  done
  printf ']'
}

now_iso() {
  date -u '+%Y-%m-%dT%H:%M:%SZ'
}

file_sha256() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" 2>/dev/null | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$f" 2>/dev/null | awk '{print $1}'
  else
    return 1
  fi
}

write_status() {
  local state="$1"
  local cur="$2"
  local target="$3"
  local message="$4"
  local dir tmp ts
  dir="$(dirname "$STATUS_FILE")"
  mkdir -p "$dir" 2>/dev/null || return 0
  tmp="${STATUS_FILE}.tmp.$$"
  ts="$(now_iso)"
  printf '{"state":"%s","current_version":"%s","target_version":"%s","message":"%s","updated_at":"%s"}\n' \
    "$(json_escape "$state")" \
    "$(json_escape "$cur")" \
    "$(json_escape "$target")" \
    "$(json_escape "$message")" \
    "$ts" > "$tmp"
  chmod 644 "$tmp" 2>/dev/null || true
  chgrp audio "$tmp" 2>/dev/null || true
  mv -f "$tmp" "$STATUS_FILE"
}

cleanup() {
  local rc=$?
  if [ -n "$WORK_DIR" ] && [ -d "$WORK_DIR" ]; then
    rm -rf "$WORK_DIR"
  fi
  if [ "$LOCK_HELD" -eq 1 ]; then
    if [ "$rc" -ne 0 ] && [ "$UPDATE_SUCCEEDED" -eq 0 ]; then
      write_status "failed" "$CURRENT_VER" "$TARGET_VER" "업데이트 중 오류가 발생했습니다 (종료 코드: ${rc}). 로그를 확인하세요."
    fi
    rm -rf "$LOCK_DIR" 2>/dev/null || true
    LOCK_HELD=0
  fi
}

trap cleanup EXIT

require_root() {
  if [ "$SKIP_ROOT_CHECK" = "1" ]; then
    return 0
  fi
  if [ "${EUID:-$(id -u)}" -ne 0 ]; then
    echo "[!] 이 명령은 루트 권한(sudo)으로 실행해야 합니다." >&2
    exit 1
  fi
}

lock_is_live() {
  if [ ! -d "$LOCK_DIR" ]; then
    return 1
  fi
  if [ -f "$LOCK_DIR/pid" ]; then
    local pid
    pid="$(cat "$LOCK_DIR/pid" 2>/dev/null || true)"
    case "$pid" in
      ''|*[!0-9]*) return 1 ;;
    esac
    if kill -0 "$pid" 2>/dev/null; then
      return 0
    fi
  fi
  return 1
}

acquire_lock() {
  local parent
  parent="$(dirname "$LOCK_DIR")"
  mkdir -p "$parent" 2>/dev/null || true
  if mkdir "$LOCK_DIR" 2>/dev/null; then
    printf '%s\n' "$$" > "$LOCK_DIR/pid"
    LOCK_HELD=1
    return 0
  fi
  if lock_is_live; then
    echo "[!] 이미 업데이트가 진행 중입니다." >&2
    exit 1
  fi
  # Stale lock cleanup
  rm -rf "$LOCK_DIR" 2>/dev/null || true
  if mkdir "$LOCK_DIR" 2>/dev/null; then
    printf '%s\n' "$$" > "$LOCK_DIR/pid"
    LOCK_HELD=1
    return 0
  fi
  echo "[!] 업데이트 잠금을 획득할 수 없습니다: $LOCK_DIR" >&2
  exit 1
}

get_arch() {
  if command -v dpkg >/dev/null 2>&1; then
    dpkg --print-architecture
  else
    uname -m
  fi
}

is_supported_arch() {
  case "$1" in
    amd64|arm64) return 0 ;;
    *) return 1 ;;
  esac
}

get_current_version() {
  local ver=""
  if command -v dpkg-query >/dev/null 2>&1; then
    ver="$(dpkg-query -W -f='${Version}\n' mt32-pipewire-core 2>/dev/null || true)"
  fi
  if [ -z "$ver" ]; then
    ver="unknown"
  fi
  printf '%s' "$ver"
}

get_installed_packages() {
  local pkg status
  for pkg in $ALL_PKGS; do
    if command -v dpkg-query >/dev/null 2>&1; then
      status="$(dpkg-query -W -f='${Status}\n' "$pkg" 2>/dev/null || true)"
      case "$status" in
        *"install ok installed"*) printf '%s\n' "$pkg" ;;
      esac
    fi
  done
}

resolve_target_user() {
  if [ -n "${MT32_TARGET_USER:-}" ] && [ "$MT32_TARGET_USER" != "root" ]; then
    printf '%s' "$MT32_TARGET_USER"
    return 0
  fi
  if [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != "root" ]; then
    printf '%s' "$SUDO_USER"
    return 0
  fi
  awk -F: '$3==1000{print $1; exit}' /etc/passwd 2>/dev/null || true
}

run_user_systemctl() {
  local user="$1"
  shift
  if [ -z "$user" ] || [ "$user" = "root" ]; then
    return 1
  fi
  local uid
  uid="$(id -u "$user" 2>/dev/null || true)"
  [ -z "$uid" ] && return 1
  if command -v runuser >/dev/null 2>&1; then
    runuser -u "$user" -- env \
      "XDG_RUNTIME_DIR=/run/user/${uid}" \
      "DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/${uid}/bus" \
      systemctl --user "$@"
  else
    su -s /bin/sh "$user" -c "XDG_RUNTIME_DIR=/run/user/${uid} DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/${uid}/bus systemctl --user $*"
  fi
}

parse_release_json() {
  local json_file="$1"
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$json_file" <<'PYEOF'
import json, sys
with open(sys.argv[1], "r", encoding="utf-8") as f:
    data = json.load(f)
tag = str(data.get("tag_name") or "").strip()
url = str(data.get("html_url") or "").strip()
pub = str(data.get("published_at") or "").strip()
print(tag)
print(url)
print(pub)
PYEOF
  else
    local tag url pub
    tag="$(sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$json_file" | head -n1 || true)"
    url="$(sed -n 's/.*"html_url"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$json_file" | head -n1 || true)"
    pub="$(sed -n 's/.*"published_at"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$json_file" | head -n1 || true)"
    printf '%s\n%s\n%s\n' "$tag" "$url" "$pub"
  fi
}

fetch_latest_release() {
  local out_file="$1"
  if ! command -v curl >/dev/null 2>&1; then
    return 1
  fi
  curl -fsSL --max-time 10 \
    -H "Accept: application/vnd.github+json" \
    -H "User-Agent: mt32-pipewire-updater" \
    "$API_URL" -o "$out_file"
}

is_valid_tag() {
  local tag="$1"
  if [[ "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-.][A-Za-z0-9.]+)?$ ]]; then
    return 0
  fi
  return 1
}

compare_gt() {
  local candidate="$1"
  local current="$2"
  if [ "$current" = "unknown" ] || [ -z "$current" ]; then
    return 0
  fi
  if command -v dpkg >/dev/null 2>&1; then
    dpkg --compare-versions "$candidate" gt "$current"
    return $?
  fi
  [ "$candidate" != "$current" ]
}

cmd_check() {
  local want_json=0
  if [ "${1:-}" = "--json" ]; then
    want_json=1
  fi

  local cur_ver arch supported="false"
  cur_ver="$(get_current_version)"
  arch="$(get_arch)"
  if is_supported_arch "$arch"; then
    supported="true"
  fi

  local pkgs=()
  local pkg_line
  while IFS= read -r pkg_line; do
    [ -n "$pkg_line" ] && pkgs+=("$pkg_line")
  done < <(get_installed_packages)

  local tmp_json
  tmp_json="$(mktemp)"
  local latest_tag="" latest_ver="" release_url="" published_at="" err_msg="" update_avail="false"

  if fetch_latest_release "$tmp_json" 2>/dev/null; then
    local parsed_lines=""
    if parsed_lines="$(parse_release_json "$tmp_json" 2>/dev/null)"; then
      latest_tag="$(printf '%s\n' "$parsed_lines" | sed -n '1p')"
      release_url="$(printf '%s\n' "$parsed_lines" | sed -n '2p')"
      published_at="$(printf '%s\n' "$parsed_lines" | sed -n '3p')"
      if is_valid_tag "$latest_tag"; then
        latest_ver="${latest_tag#v}"
        if compare_gt "$latest_ver" "$cur_ver"; then
          update_avail="true"
        fi
      else
        err_msg="릴리즈 태그 형식이 올바르지 않습니다: ${latest_tag}"
        latest_tag=""
      fi
    else
      err_msg="GitHub 릴리즈 응답을 파싱할 수 없습니다."
    fi
  else
    err_msg="GitHub Releases API에 연결할 수 없습니다."
  fi
  rm -f "$tmp_json"

  if [ "$want_json" -eq 1 ]; then
    printf '{"current_version":"%s","latest_version":"%s","latest_tag":"%s","update_available":%s,"supported":%s,"arch":"%s","installed_packages":%s,"release_url":"%s","published_at":"%s","repo":"%s","error":"%s"}\n' \
      "$(json_escape "$cur_ver")" \
      "$(json_escape "$latest_ver")" \
      "$(json_escape "$latest_tag")" \
      "$update_avail" \
      "$supported" \
      "$(json_escape "$arch")" \
      "$(json_array_words ${pkgs[@]+"${pkgs[@]}"})" \
      "$(json_escape "$release_url")" \
      "$(json_escape "$published_at")" \
      "$(json_escape "$REPO")" \
      "$(json_escape "$err_msg")"
    return 0
  fi

  echo "저장소        : $REPO"
  echo "아키텍처      : $arch (자동 업데이트 지원: $supported)"
  echo "설치된 패키지 : ${pkgs[*]:-none}"
  echo "현재 버전     : $cur_ver"
  if [ -n "$err_msg" ]; then
    echo "오류          : $err_msg" >&2
    return 1
  fi
  echo "최신 버전     : $latest_ver ($latest_tag)"
  if [ "$update_avail" = "true" ]; then
    echo "상태          : 업데이트 가능 -> sudo midi-ctl update"
  else
    echo "상태          : 최신 버전입니다."
  fi
}

cmd_status() {
  local want_json=0
  if [ "${1:-}" = "--json" ]; then
    want_json=1
  fi
  if [ -f "$STATUS_FILE" ]; then
    if [ "$want_json" -eq 1 ]; then
      cat "$STATUS_FILE"
    else
      echo "상태 파일: $STATUS_FILE"
      cat "$STATUS_FILE"
    fi
  else
    if [ "$want_json" -eq 1 ]; then
      printf '{"state":"idle"}\n'
    else
      echo "업데이트 상태: idle"
    fi
  fi
}

verify_sha256_entry() {
  local sums_file="$1"
  local deb_path="$2"
  local deb_name expected actual
  deb_name="$(basename "$deb_path")"
  expected="$(awk -v name="$deb_name" '
    NF >= 2 {
      f = $2
      sub(/^\*/, "", f)
      sub(/^\.\//, "", f)
      if (f == name) {
        print tolower($1)
        exit
      }
    }
  ' "$sums_file")"
  if [ -z "$expected" ]; then
    echo "[!] SHA256SUMS에서 파일 해시를 찾을 수 없습니다: $deb_name" >&2
    return 1
  fi
  actual="$(file_sha256 "$deb_path" | tr 'A-F' 'a-f')"
  if [ -z "$actual" ] || [ "$actual" != "$expected" ]; then
    echo "[!] SHA-256 무결성 검증 실패: $deb_name (기대: $expected, 실제: $actual)" >&2
    return 1
  fi
  echo " -> SHA-256 검증 통과: $deb_name"
  return 0
}

cmd_apply() {
  local force=0
  if [ "${1:-}" = "--force" ]; then
    force=1
  fi

  require_root
  acquire_lock

  CURRENT_VER="$(get_current_version)"
  local arch
  arch="$(get_arch)"
  if ! is_supported_arch "$arch"; then
    local msg="지원하지 않는 아키텍처입니다(${arch}). 소스에서 직접 빌드해 주세요."
    echo "[!] $msg" >&2
    write_status "failed" "$CURRENT_VER" "" "$msg"
    UPDATE_SUCCEEDED=1
    exit 1
  fi

  local pkgs=()
  local pkg_line
  while IFS= read -r pkg_line; do
    [ -n "$pkg_line" ] && pkgs+=("$pkg_line")
  done < <(get_installed_packages)
  if [ "${#pkgs[@]}" -eq 0 ]; then
    local msg="설치된 mt32-pipewire 패키지를 찾을 수 없습니다."
    echo "[!] $msg" >&2
    write_status "failed" "$CURRENT_VER" "" "$msg"
    UPDATE_SUCCEEDED=1
    exit 1
  fi

  write_status "running" "$CURRENT_VER" "" "GitHub Releases에서 최신 버전 정보를 확인하는 중..."
  WORK_DIR="$(mktemp -d)"

  local api_json="$WORK_DIR/release.json"
  if ! fetch_latest_release "$api_json"; then
    local msg="GitHub Releases API에 연결할 수 없습니다."
    echo "[!] $msg" >&2
    write_status "failed" "$CURRENT_VER" "" "$msg"
    UPDATE_SUCCEEDED=1
    exit 1
  fi

  local parsed_lines latest_tag latest_ver
  parsed_lines="$(parse_release_json "$api_json")"
  latest_tag="$(printf '%s\n' "$parsed_lines" | sed -n '1p')"
  if ! is_valid_tag "$latest_tag"; then
    local msg="릴리즈 태그 형식이 올바르지 않습니다: ${latest_tag}"
    echo "[!] $msg" >&2
    write_status "failed" "$CURRENT_VER" "" "$msg"
    UPDATE_SUCCEEDED=1
    exit 1
  fi

  latest_ver="${latest_tag#v}"
  TARGET_VER="$latest_ver"

  if [ "$force" -eq 0 ] && ! compare_gt "$latest_ver" "$CURRENT_VER"; then
    local msg="이미 최신 버전(${CURRENT_VER})입니다."
    echo "[mt32-pipewire-update] $msg"
    write_status "up_to_date" "$CURRENT_VER" "$latest_ver" "$msg"
    UPDATE_SUCCEEDED=1
    return 0
  fi

  echo "=== mt32-pipewire 업데이트 시작: ${CURRENT_VER} -> ${latest_ver} (${arch}) ==="
  echo " -> 대상 패키지: ${pkgs[*]}"

  write_status "running" "$CURRENT_VER" "$latest_ver" "SHA256SUMS 및 패키지 다운로드 중 (${latest_tag})..."

  local sums_file="$WORK_DIR/SHA256SUMS-${arch}.txt"
  if ! curl -fsSL --max-time 30 "${DOWNLOAD_BASE}/${latest_tag}/SHA256SUMS-${arch}.txt" -o "$sums_file"; then
    local msg="SHA256SUMS-${arch}.txt 다운로드에 실패했습니다."
    echo "[!] $msg" >&2
    write_status "failed" "$CURRENT_VER" "$latest_ver" "$msg"
    UPDATE_SUCCEEDED=1
    exit 1
  fi

  local deb_files=()
  local pkg deb_name deb_path
  for pkg in "${pkgs[@]}"; do
    deb_name="${pkg}_${latest_ver}_${arch}.deb"
    deb_path="$WORK_DIR/$deb_name"
    echo " -> 다운로드: $deb_name"
    if ! curl -fsSL --max-time 180 "${DOWNLOAD_BASE}/${latest_tag}/${deb_name}" -o "$deb_path"; then
      local msg="패키지 다운로드에 실패했습니다: $deb_name"
      echo "[!] $msg" >&2
      write_status "failed" "$CURRENT_VER" "$latest_ver" "$msg"
      UPDATE_SUCCEEDED=1
      exit 1
    fi
    deb_files+=("$deb_path")
  done

  write_status "running" "$CURRENT_VER" "$latest_ver" "패키지 SHA-256 무결성 검증 중..."
  for deb_path in "${deb_files[@]}"; do
    if ! verify_sha256_entry "$sums_file" "$deb_path"; then
      write_status "failed" "$CURRENT_VER" "$latest_ver" "SHA-256 무결성 검증에 실패했습니다: $(basename "$deb_path")"
      UPDATE_SUCCEEDED=1
      exit 1
    fi
  done

  local target_user
  target_user="$(resolve_target_user)"
  local active_units=()
  local dash_was_active=0
  local unit
  if [ -n "$target_user" ] && id "$target_user" >/dev/null 2>&1; then
    for unit in $NON_DASH_UNITS; do
      if run_user_systemctl "$target_user" is-active --quiet "$unit" 2>/dev/null; then
        active_units+=("$unit")
      fi
    done
    if run_user_systemctl "$target_user" is-active --quiet "midi-dashboard.service" 2>/dev/null; then
      dash_was_active=1
    fi
  fi

  write_status "running" "$CURRENT_VER" "$latest_ver" "패키지 설치 중 (${latest_ver})..."
  echo "=== apt-get 패키지 설치 중 ==="
  DEBIAN_FRONTEND=noninteractive apt-get update
  DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    -o Dpkg::Options::="--force-confdef" \
    -o Dpkg::Options::="--force-confold" \
    "${deb_files[@]}"

  if [ -n "$target_user" ] && id "$target_user" >/dev/null 2>&1; then
    run_user_systemctl "$target_user" daemon-reload 2>/dev/null || true
    for unit in ${active_units[@]+"${active_units[@]}"}; do
      echo " -> 서비스 재시작: $unit"
      run_user_systemctl "$target_user" restart "$unit" 2>/dev/null || true
    done
  fi

  UPDATE_SUCCEEDED=1
  write_status "completed" "$latest_ver" "$latest_ver" "v${latest_ver} 업데이트가 완료되었습니다."
  echo "=== mt32-pipewire 업데이트 완료: v${latest_ver} ==="

  if [ "$dash_was_active" -eq 1 ] && [ -n "$target_user" ] && id "$target_user" >/dev/null 2>&1; then
    echo " -> midi-dashboard.service 재시작"
    run_user_systemctl "$target_user" restart "midi-dashboard.service" 2>/dev/null || true
  fi
}

cmd_apply_bg() {
  require_root
  if lock_is_live; then
    echo "[!] 이미 업데이트가 진행 중입니다." >&2
    exit 1
  fi

  local cur_ver target_user log_dir
  cur_ver="$(get_current_version)"
  target_user="$(resolve_target_user)"
  log_dir="$(dirname "$LOG_FILE")"
  mkdir -p "$log_dir" 2>/dev/null || true
  : > "$LOG_FILE"
  chmod 644 "$LOG_FILE" 2>/dev/null || true
  chgrp audio "$LOG_FILE" 2>/dev/null || true

  write_status "running" "$cur_ver" "" "백그라운드 업데이트를 시작하는 중..."

  local abs_self
  abs_self="$(cd "$(dirname "$SELF_PATH")" && pwd)/$(basename "$SELF_PATH")"

  if command -v systemd-run >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
    systemctl reset-failed mt32-pipewire-update.service >/dev/null 2>&1 || true
    systemd-run --quiet \
      --unit=mt32-pipewire-update \
      --property=CollectMode=inactive-or-failed \
      --setenv="MT32_TARGET_USER=${target_user}" \
      /bin/bash -c "exec '${abs_self}' --apply >>'${LOG_FILE}' 2>&1"
  else
    MT32_TARGET_USER="${target_user}" \
      nohup "$abs_self" --apply </dev/null >>"$LOG_FILE" 2>&1 &
  fi

  echo "백그라운드 업데이트를 시작했습니다. 로그: $LOG_FILE"
}

usage() {
  cat <<EOF
사용법: $(basename "$0") [옵션]

옵션:
  --check [--json]   GitHub Releases에서 최신 버전 확인
  --status [--json]  백그라운드 업데이트 상태 조회
  --apply [--force]  다운로드, SHA-256 검증, 업그레이드 및 서비스 재시작
  --apply-bg         분리된 백그라운드 작업으로 업데이트 실행
  -h, --help         도움말 표시
EOF
}

case "${1:-}" in
  --check|check)
    shift
    cmd_check "${1:-}"
    ;;
  --status|status)
    shift
    cmd_status "${1:-}"
    ;;
  --apply|apply)
    shift
    cmd_apply "${1:-}"
    ;;
  --apply-bg)
    cmd_apply_bg
    ;;
  -h|--help)
    usage
    ;;
  *)
    usage >&2
    exit 1
    ;;
esac
