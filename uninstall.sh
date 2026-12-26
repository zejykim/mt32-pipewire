#!/usr/bin/env bash
# ==============================================================================
# mt32-pipewire 제거 스크립트
# - 기본값: 패키지·서비스·Nginx 설정 제거 (ROM / SoundFont / 사용자 설정은 보존)
# - --purge-data: ROM / SoundFont / /etc/mt32-pipewire / ~/.config/mt32-pipewire 삭제
# ==============================================================================

set -euo pipefail
export PATH="$HOME/.local/bin:$PATH:/usr/sbin:/sbin"
if command -v id >/dev/null 2>&1; then
  export XDG_RUNTIME_DIR="${XDG_RUNTIME_DIR:-/run/user/$(id -u)}"
fi

INSTALL_DIR="/srv/mt32-pipewire"
ASSUME_YES=0
PURGE_DATA=0
KEEP_NGINX=0

usage() {
  cat <<EOF
사용법: ./uninstall.sh [옵션]

옵션:
  -y, --yes       확인 프롬프트 없이 기본 제거 진행 (ROM/SoundFont 보존)
  --purge-data    ROM/SoundFont(/var/lib/munt, /var/lib/fluidsynth) 및 설정 파일도 함께 삭제
  --keep-nginx    Nginx 사이트 설정(/etc/nginx/sites-*/midi-dashboard) 유지
  -h, --help      도움말 표시
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes)     ASSUME_YES=1; shift ;;
    --purge-data) PURGE_DATA=1; shift ;;
    --keep-nginx) KEEP_NGINX=1; shift ;;
    -h|--help)    usage; exit 0 ;;
    *)            echo "[!] 알 수 없는 옵션: $1" >&2; usage; exit 1 ;;
  esac
done

if [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
  echo "⚠️  mt32-pipewire 패키지 및 서비스를 제거합니다."
  echo "   - 패키지: mt32-pipewire-web, mt32-pipewire-hat, mt32-pipewire-core"
  echo "   - 설치 경로: $INSTALL_DIR"
  echo "   - Nginx 설정: $([ "$KEEP_NGINX" -eq 1 ] && echo '유지' || echo '제거')"
  echo "   - 공용 OS 패키지(pipewire, fluidsynth, nginx)는 제거하지 않습니다."
  echo "   - ROM/SoundFont 데이터는 --purge-data 없이는 보존됩니다."
  read -rp "계속 진행하시겠습니까? [y/N]: " CONFIRM
  case "$CONFIRM" in
    [yY]|[yY][eE][sS]) ;;
    *)
      echo "취소되었습니다."
      exit 0
      ;;
  esac
fi

echo "=== [1/4] 서비스 중지 및 정리 ==="
USER_UNITS=(
  midi-dashboard.service
  midi-panel.service
  uart-midi.service
  midi-auto-connect.service
  munt.service
  mt32-fluidsynth.service
)
if command -v systemctl >/dev/null 2>&1; then
  for unit in "${USER_UNITS[@]}"; do
    systemctl --user disable --now "$unit" 2>/dev/null || true
    systemctl --user unmask "$unit" 2>/dev/null || true
  done
  systemctl --user daemon-reload 2>/dev/null || true
  sudo systemctl disable --now uart-midi.service 2>/dev/null || true
fi

echo "=== [2/4] Nginx 사이트 설정 정리 ==="
if [ "$KEEP_NGINX" -eq 1 ]; then
  echo " -> --keep-nginx 옵션으로 Nginx 설정을 유지합니다."
else
  NGINX_REMOVED=0
  if [ -e /etc/nginx/sites-enabled/midi-dashboard ] || [ -L /etc/nginx/sites-enabled/midi-dashboard ]; then
    sudo rm -f /etc/nginx/sites-enabled/midi-dashboard
    NGINX_REMOVED=1
  fi
  if [ -e /etc/nginx/sites-available/midi-dashboard ]; then
    sudo rm -f /etc/nginx/sites-available/midi-dashboard
    NGINX_REMOVED=1
  fi
  if [ "$NGINX_REMOVED" -eq 1 ] && command -v nginx >/dev/null 2>&1; then
    if sudo nginx -t; then
      if sudo systemctl is-active --quiet nginx; then
        sudo systemctl reload nginx
      fi
      echo " -> Nginx 설정(midi-dashboard)을 제거하고 재적용했습니다."
    else
      echo "⚠️  nginx -t 검증에 실패했습니다. /etc/nginx/ 설정을 확인하세요."
    fi
  else
    echo " -> 제거할 Nginx 사이트 설정이 없습니다."
  fi
fi

echo "=== [3/4] Debian 패키지 제거 ==="
REMOVE_PKGS=()
if command -v dpkg >/dev/null 2>&1; then
  for pkg in mt32-pipewire-web mt32-pipewire-hat mt32-pipewire-core; do
    if dpkg -s "$pkg" >/dev/null 2>&1; then
      REMOVE_PKGS+=("$pkg")
    fi
  done
fi
if [ "${#REMOVE_PKGS[@]}" -gt 0 ]; then
  sudo apt-get purge -y "${REMOVE_PKGS[@]}"
else
  echo " -> 설치된 mt32-pipewire 패키지가 없습니다."
fi

if [ -L /usr/local/bin/midi-ctl ]; then
  sudo rm -f /usr/local/bin/midi-ctl
fi
if [ ! -d "$INSTALL_DIR/.git" ] && [ -d "$INSTALL_DIR" ]; then
  sudo rmdir "$INSTALL_DIR/bin" "$INSTALL_DIR/lib" "$INSTALL_DIR" 2>/dev/null || true
fi
if command -v ldconfig >/dev/null 2>&1; then
  sudo ldconfig || true
fi

echo "=== [4/4] 데이터 및 설정 정리 ==="
if [ "$PURGE_DATA" -eq 0 ] && [ "$ASSUME_YES" -eq 0 ] && [ -t 0 ]; then
  if [ -d /var/lib/munt ] || [ -d /var/lib/fluidsynth ] || [ -d /etc/mt32-pipewire ] || [ -d "$HOME/.config/mt32-pipewire" ]; then
    read -rp "   ROM/SoundFont(/var/lib/munt, /var/lib/fluidsynth) 및 설정 파일도 삭제하시겠습니까? [y/N]: " INPUT_PURGE
    case "$INPUT_PURGE" in
      [yY]|[yY][eE][sS]) PURGE_DATA=1 ;;
    esac
  fi
fi

if [ "$PURGE_DATA" -eq 1 ]; then
  rm -rf "$HOME/.config/mt32-pipewire"
  sudo rm -rf /etc/mt32-pipewire /var/lib/munt /var/lib/fluidsynth
  echo " -> ROM/SoundFont 및 설정 파일을 삭제했습니다."
else
  echo " -> ROM/SoundFont 및 설정 파일은 보존했습니다."
fi

echo ""
echo "=========================================================="
echo " ✅ mt32-pipewire 제거가 완료되었습니다."
echo "   - HAT 부트 오버레이(/boot/firmware/config.txt)는 안전을 위해 자동 수정하지 않습니다."
echo "   - 공용 OS 패키지(pipewire, fluidsynth, nginx)는 유지됩니다."
echo "=========================================================="
