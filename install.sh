#!/usr/bin/env bash
# ==============================================================================
# mt32-pipewire 통합 설치 스크립트
# - 설치 경로: /srv/mt32-pipewire (core / hat / web .deb 패키지 자동 확보 및 설치)
# - GitHub Releases 다운로드(--repo) 또는 로컬 .deb / 소스 빌드 자동 선택
# - APP_PORT 사전 충돌 점검 및 Nginx 리버스 프록시(setup-nginx.sh) 선택 연동
# ==============================================================================

set -euo pipefail
export PATH="$HOME/.local/bin:$PATH:/usr/sbin:/sbin"
if command -v id >/dev/null 2>&1; then
  export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
INSTALL_DIR="/srv/mt32-pipewire"
PKG_VER="1.1.0"
REPO=""
APP_PORT="${APP_PORT:-}"
SETUP_NGINX="${SETUP_NGINX:-}"
WITH_HAT=""
WITH_WEB=1
WEB_BIN=""
ASSUME_YES=0

usage() {
  cat <<EOF
사용법: ./install.sh [옵션]

옵션:
  --port PORT       Midi Dashboard 백엔드 포트 지정 (기본값: 8080, 환경변수 APP_PORT)
  --with-hat        mt32-pipewire-hat 패키지 강제 포함
  --no-hat          mt32-pipewire-hat 패키지 제외
  --no-web          mt32-pipewire-web (Midi Dashboard) 패키지 제외
  --repo OWNER/REPO GitHub Releases에서 .deb 패키지 다운로드 설치
  --version VER     설치/빌드할 패키지 버전 (기본값: $PKG_VER)
  --web-bin PATH    로컬 빌드 시 사전 빌드된 midi-dashboard 정적 바이너리 경로
  --skip-nginx      Nginx 리버스 프록시 설정 건너뛰기
  -y, --yes         비대화형 모드로 기본값 진행
  -h, --help        도움말 표시

설치 경로: $INSTALL_DIR
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --port)       APP_PORT="${2:?포트를 지정하세요}"; shift 2 ;;
    --port=*)     APP_PORT="${1#*=}"; shift ;;
    --with-hat)   WITH_HAT=1; shift ;;
    --no-hat)     WITH_HAT=0; shift ;;
    --no-web)     WITH_WEB=0; shift ;;
    --repo)       REPO="${2:?저장소(OWNER/REPO)를 지정하세요}"; shift 2 ;;
    --repo=*)     REPO="${1#*=}"; shift ;;
    --version)    PKG_VER="${2:?버전을 지정하세요}"; shift 2 ;;
    --version=*)  PKG_VER="${1#*=}"; shift ;;
    --web-bin)    WEB_BIN="${2:?바이너리 경로를 지정하세요}"; shift 2 ;;
    --web-bin=*)  WEB_BIN="${1#*=}"; shift ;;
    --skip-nginx) SETUP_NGINX="no"; shift ;;
    -y|--yes)     ASSUME_YES=1; shift ;;
    -h|--help)    usage; exit 0 ;;
    *)            echo "[!] 알 수 없는 옵션: $1" >&2; usage; exit 1 ;;
  esac
done

if ! command -v dpkg >/dev/null 2>&1 || ! command -v apt-get >/dev/null 2>&1; then
  echo "[!] Debian / Ubuntu / Raspberry Pi OS 환경에서만 실행할 수 있습니다." >&2
  exit 1
fi

ARCH="$(dpkg --print-architecture)"
if [ -z "$WITH_HAT" ]; then
  case "$ARCH" in
    arm64|armhf) WITH_HAT=1 ;;
    *)           WITH_HAT=0 ;;
  esac
fi

echo "=========================================================="
echo " mt32-pipewire 설치 마법사"
echo "  - 설치 경로 : $INSTALL_DIR"
echo "  - 아키텍처  : $ARCH"
echo "  - 버전      : $PKG_VER"
echo "  - 구성      : core=1, hat=$WITH_HAT, web=$WITH_WEB"
echo "=========================================================="

# 1. 웹 대시보드 백엔드 포트 결정 및 충돌 사전 점검
if [ "$WITH_WEB" -eq 1 ]; then
  if [ -z "$APP_PORT" ]; then
    if [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
      read -rp "Midi Dashboard 백엔드 포트를 입력하세요 [기본값: 8080]: " INPUT_PORT
      APP_PORT="${INPUT_PORT:-8080}"
    else
      APP_PORT="8080"
    fi
  fi

  if command -v ss >/dev/null 2>&1; then
    while true; do
      PORT_CONFLICT="$(sudo ss -tlnp 2>/dev/null | grep -E ":${APP_PORT}\b" | grep -v "midi-dashboard" || true)"
      if [ -z "$PORT_CONFLICT" ]; then
        break
      fi
      echo "⚠️  포트 ${APP_PORT}번이 이미 다른 서비스에서 사용 중입니다:"
      echo "$PORT_CONFLICT"
      if [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
        read -rp "   다른 백엔드 포트를 입력하세요 [예: 18080]: " NEW_PORT
        APP_PORT="${NEW_PORT:-18080}"
      else
        echo "   비대화형 모드: 대체 포트 18080으로 자동 변경합니다."
        APP_PORT="18080"
        break
      fi
    done
  fi
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

PKGS=("mt32-pipewire-core")
[ "$WITH_HAT" -eq 1 ] && PKGS+=("mt32-pipewire-hat")
[ "$WITH_WEB" -eq 1 ] && PKGS+=("mt32-pipewire-web")

DEB_FILES=()

# 2. 패키지 확보 (GitHub Releases -> 로컬 .deb -> 소스 빌드)
find_local_deb() {
  local pkg="$1"
  local candidate
  for candidate in \
    "$SCRIPT_DIR/${pkg}_${PKG_VER}_${ARCH}.deb" \
    "$SCRIPT_DIR/dist/${pkg}_${PKG_VER}_${ARCH}.deb"; do
    if [ -f "$candidate" ]; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  return 1
}

if [ -n "$REPO" ]; then
  echo "=== [1/4] GitHub Releases에서 패키지 다운로드 중 (${REPO}, v${PKG_VER}) ==="
  BASE_URL="https://github.com/${REPO}/releases/download/v${PKG_VER}"
  for pkg in "${PKGS[@]}"; do
    dest="$WORK_DIR/${pkg}_${PKG_VER}_${ARCH}.deb"
    echo " -> ${pkg}_${PKG_VER}_${ARCH}.deb"
    curl -fsSL "${BASE_URL}/${pkg}_${PKG_VER}_${ARCH}.deb" -o "$dest"
    DEB_FILES+=("$dest")
  done
else
  ALL_LOCAL=1
  for pkg in "${PKGS[@]}"; do
    if deb="$(find_local_deb "$pkg")"; then
      DEB_FILES+=("$deb")
    else
      ALL_LOCAL=0
      break
    fi
  done

  if [ "$ALL_LOCAL" -eq 1 ]; then
    echo "=== [1/4] 로컬 .deb 패키지 사용 ==="
    for deb in "${DEB_FILES[@]}"; do
      echo " -> $deb"
    done
  else
    echo "=== [1/4] 로컬 소스에서 .deb 패키지 빌드 중 ==="
    DEB_FILES=()
    BUILD_ARGS=(--version "$PKG_VER" --fetch)
    [ "$WITH_HAT" -eq 1 ] && BUILD_ARGS+=(--all)
    [ "$WITH_WEB" -eq 0 ] && BUILD_ARGS+=(--no-web)

    if [ "$WITH_WEB" -eq 1 ] && [ -z "$WEB_BIN" ]; then
      GO_ARCH="$ARCH"
      [ "$ARCH" = "armhf" ] && GO_ARCH="arm"
      for cand in \
        "$SCRIPT_DIR/dist/midi-dashboard-linux-${GO_ARCH}" \
        "$SCRIPT_DIR/dist/midi-dashboard" \
        "$SCRIPT_DIR/midi-dashboard-linux"; do
        if [ -f "$cand" ]; then
          WEB_BIN="$cand"
          break
        fi
      done
    fi
    if [ -n "$WEB_BIN" ]; then
      BUILD_ARGS+=(--web-bin "$WEB_BIN")
    fi

    (
      cd "$WORK_DIR"
      sudo "$SCRIPT_DIR/build-mt32-pipewire.sh" "${BUILD_ARGS[@]}"
    )
    for pkg in "${PKGS[@]}"; do
      deb="$WORK_DIR/${pkg}_${PKG_VER}_${ARCH}.deb"
      if [ ! -f "$deb" ]; then
        echo "[!] 빌드된 패키지를 찾을 수 없습니다: $deb" >&2
        exit 1
      fi
      DEB_FILES+=("$deb")
    done
  fi
fi

# 3. 패키지 설치
echo "=== [2/4] Debian 패키지 설치 중 ==="
sudo apt-get update
sudo apt-get install -y --no-install-recommends "${DEB_FILES[@]}"

# 사용자 systemd 버스가 활성 상태이면 코어 서비스 즉시 기동
if command -v systemctl >/dev/null 2>&1; then
  systemctl --user daemon-reload >/dev/null 2>&1 || true
  systemctl --user enable --now mt32-fluidsynth.service midi-auto-connect.service >/dev/null 2>&1 || true
fi

# 4. 웹 포트 반영 및 사용자 서비스 재시작
if [ "$WITH_WEB" -eq 1 ]; then
  echo "=== [3/4] Midi Dashboard 설정 반영 중 (포트: ${APP_PORT}) ==="
  WEB_ENV_TMP="$WORK_DIR/web.env"
  cat <<EOF > "$WEB_ENV_TMP"
# mt32-pipewire-web (midi-dashboard) 설정
MIDI_DASHBOARD_HOST=0.0.0.0
MIDI_DASHBOARD_PORT=${APP_PORT}
EOF
  sudo install -m 644 "$WEB_ENV_TMP" /etc/mt32-pipewire/web.env

  if command -v systemctl >/dev/null 2>&1; then
    systemctl --user daemon-reload >/dev/null 2>&1 || true
    systemctl --user enable --now midi-dashboard.service >/dev/null 2>&1 || true
    systemctl --user restart midi-dashboard.service >/dev/null 2>&1 || true
  fi

  echo "=== [4/4] Nginx 리버스 프록시 설정 확인 중 ==="
  if [ -z "$SETUP_NGINX" ]; then
    if [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
      read -rp "   Nginx 리버스 프록시를 함께 설정하시겠습니까? [Y/n]: " INPUT_NGINX
      case "$INPUT_NGINX" in
        [nN]|[nN][oO]) SETUP_NGINX="no" ;;
        *) SETUP_NGINX="yes" ;;
      esac
    else
      SETUP_NGINX="yes"
    fi
  fi

  if [ "$SETUP_NGINX" = "yes" ]; then
    NGINX_SCRIPT="$INSTALL_DIR/setup-nginx.sh"
    [ ! -f "$NGINX_SCRIPT" ] && NGINX_SCRIPT="$SCRIPT_DIR/setup-nginx.sh"
    chmod +x "$NGINX_SCRIPT" 2>/dev/null || true
    APP_PORT="$APP_PORT" "$NGINX_SCRIPT"
  else
    echo "   Nginx 설정을 건너뛰었습니다. 나중에 아래 명령으로 설정할 수 있습니다:"
    echo "   APP_PORT=${APP_PORT} sudo ${INSTALL_DIR}/setup-nginx.sh"
  fi
fi

IP_ADDR="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
[ -z "$IP_ADDR" ] && IP_ADDR="<SERVER_IP>"

echo ""
echo "=========================================================="
echo " 🎉 mt32-pipewire 설치가 완료되었습니다!"
echo "  - 설치 경로      : $INSTALL_DIR"
if [ "$WITH_WEB" -eq 1 ]; then
  echo "  - Midi Dashboard : http://${IP_ADDR}:${APP_PORT}"
fi
echo "  - MT-32 ROM 경로 : /var/lib/munt/roms/"
echo "  - SoundFont 경로 : /var/lib/fluidsynth/soundfonts/"
echo "  - 제거 스크립트  : ${INSTALL_DIR}/uninstall.sh"
echo "  - 안내           : 권한/UART/I2C 적용을 위해 'sudo reboot'를 권장합니다."
echo "=========================================================="
