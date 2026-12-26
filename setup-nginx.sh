#!/usr/bin/env bash
# ==============================================================================
# Nginx Reverse Proxy Setup Script for Midi Dashboard (mt32-pipewire-web)
# - 단독 서버 및 다중 서비스 공존 서버(music-dashboard 등) 자동 판별 지원
# - 80포트 비-Nginx 웹 서버 보호, WebSocket/SSE 호환, 무중단 reload 적용
# ==============================================================================

set -euo pipefail
export PATH="$PATH:/usr/sbin:/sbin"

APP_PORT="${APP_PORT:-8080}"
CONF_PATH="/etc/nginx/sites-available/midi-dashboard"
ENABLED_PATH="/etc/nginx/sites-enabled/midi-dashboard"

# 1. 80포트가 Nginx 외 다른 웹서버(Apache 등)에 의해 이미 사용 중인지 확인
if command -v ss >/dev/null 2>&1; then
  PORT80_INFO="$(sudo ss -tlnp 2>/dev/null | grep -E ':(80)\b' || true)"
  if [ -n "$PORT80_INFO" ] && ! echo "$PORT80_INFO" | grep -qi "nginx"; then
    echo "⚠️  80번 포트가 다른 웹 서비스에 의해 이미 사용 중입니다:"
    echo "$PORT80_INFO"
    echo "   기존 서비스 보호를 위해 Nginx 설정을 건너뜁니다."
    echo "   대시보드는 http://<서버_IP>:${APP_PORT} 으로 접속할 수 있습니다."
    exit 0
  fi
fi

echo "🌐 [1/4] Nginx 설치 확인 중..."
if ! command -v nginx >/dev/null 2>&1; then
  sudo apt-get update -y
  sudo apt-get install -y nginx
else
  echo "   이미 Nginx가 설치되어 있습니다."
fi

echo "📝 [2/4] Nginx 리버스 프록시 설정 생성 중 (백엔드 포트: ${APP_PORT})..."

# 다른 활성 사이트 또는 기존 default_server 존재 여부 확인
OTHER_SITES="$(find /etc/nginx/sites-enabled -maxdepth 1 \( -type l -o -type f \) \
  ! -name "midi-dashboard" ! -name "default" 2>/dev/null || true)"
OTHER_DEFAULT_SERVER="$(grep -rn "default_server" /etc/nginx/sites-enabled/ 2>/dev/null \
  | grep -v "/midi-dashboard:" | grep -v "/default:" || true)"

DEFAULT_HOSTNAME="${NGINX_DEFAULT_HOSTNAME:-midi.local}"
NGINX_COEXIST_MODE="${NGINX_COEXIST_MODE:-}"
NGINX_LISTEN_PORT="${NGINX_LISTEN_PORT:-}"
NGINX_SERVER_NAME="${NGINX_SERVER_NAME:-}"

if [ -n "$OTHER_SITES" ] || [ -n "$OTHER_DEFAULT_SERVER" ]; then
  echo "ℹ️  기존에 등록된 다른 Nginx 사이트가 감지되었습니다 (다중 서비스 공존 모드)."
  IS_STANDALONE=0

  if [ -z "$NGINX_COEXIST_MODE" ] && [ -t 0 ]; then
    echo "   접속 분리 방식을 선택하세요:"
    echo "     1) 호스트명(도메인) 분기 (예: http://${DEFAULT_HOSTNAME}, 80포트 공유) [기본값]"
    echo "     2) 별도 포트 분기 (예: http://<서버_IP>:8081, IP로 바로 접속)"
    read -rp "   선택 [1/2, 기본값: 1]: " INPUT_MODE
    NGINX_COEXIST_MODE="${INPUT_MODE:-1}"
  fi
  NGINX_COEXIST_MODE="${NGINX_COEXIST_MODE:-1}"

  if [ "$NGINX_COEXIST_MODE" = "2" ]; then
    if [ -z "$NGINX_LISTEN_PORT" ] && [ -t 0 ]; then
      read -rp "   Midi Dashboard용 Nginx 접속 포트를 입력하세요 [기본값: 8081]: " INPUT_LISTEN_PORT
      NGINX_LISTEN_PORT="${INPUT_LISTEN_PORT:-8081}"
    fi
    NGINX_LISTEN_PORT="${NGINX_LISTEN_PORT:-8081}"
    LISTEN_DIRECTIVE="listen ${NGINX_LISTEN_PORT};"
    LISTEN_V6_DIRECTIVE="listen [::]:${NGINX_LISTEN_PORT};"
    SERVER_NAME_LINE="server_name _;"
    DISPLAY_LISTEN_PORT="$NGINX_LISTEN_PORT"
  else
    if [ -z "$NGINX_SERVER_NAME" ] && [ -t 0 ]; then
      read -rp "   Midi Dashboard에 사용할 호스트명(도메인)을 입력하세요 [기본값: ${DEFAULT_HOSTNAME}]: " INPUT_SERVER_NAME
      NGINX_SERVER_NAME="${INPUT_SERVER_NAME:-$DEFAULT_HOSTNAME}"
    fi
    NGINX_SERVER_NAME="${NGINX_SERVER_NAME:-$DEFAULT_HOSTNAME}"
    LISTEN_DIRECTIVE="listen 80;"
    LISTEN_V6_DIRECTIVE="listen [::]:80;"
    SERVER_NAME_LINE="server_name ${NGINX_SERVER_NAME};"
    DISPLAY_LISTEN_PORT="80"
  fi
else
  echo "ℹ️  단독 서버 모드로 설정합니다 (80포트 기본 연결)."
  LISTEN_DIRECTIVE="listen 80 default_server;"
  LISTEN_V6_DIRECTIVE="listen [::]:80 default_server;"
  SERVER_NAME_LINE="server_name ${NGINX_SERVER_NAME:-_};"
  DISPLAY_LISTEN_PORT="80"
  IS_STANDALONE=1
fi

sudo tee "$CONF_PATH" > /dev/null <<EOF
server {
    ${LISTEN_DIRECTIVE}
    ${LISTEN_V6_DIRECTIVE}

    ${SERVER_NAME_LINE}

    client_max_body_size 512M;

    location / {
        proxy_pass http://127.0.0.1:${APP_PORT};
        proxy_http_version 1.1;

        # WebSocket 및 SSE 실시간 스트리밍 지원
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection "upgrade";

        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;

        proxy_read_timeout 86400s;
        proxy_send_timeout 86400s;
        proxy_buffering off;
        proxy_cache off;
    }
}
EOF

if [ "$IS_STANDALONE" -eq 1 ]; then
  sudo rm -f /etc/nginx/sites-enabled/default
fi
sudo ln -sf "$CONF_PATH" "$ENABLED_PATH"

echo "🔍 [3/4] Nginx 설정 문법 검사..."
sudo nginx -t

echo "🚀 [4/4] Nginx 서비스 적용 및 자동 실행 등록..."
sudo systemctl enable nginx
if sudo systemctl is-active --quiet nginx; then
  sudo systemctl reload nginx
else
  sudo systemctl restart nginx
fi

IP_ADDR="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
[ -z "$IP_ADDR" ] && IP_ADDR="<SERVER_IP>"
echo ""
echo "=============================================================================="
echo "🎉 Nginx 리버스 프록시 설정이 완료되었습니다!"
if [ "$IS_STANDALONE" -eq 1 ]; then
  echo "👉 http://${IP_ADDR}"
elif [ "$NGINX_COEXIST_MODE" = "2" ]; then
  echo "👉 http://${IP_ADDR}:${DISPLAY_LISTEN_PORT}  (직접 포트: http://${IP_ADDR}:${APP_PORT})"
else
  echo "👉 http://${NGINX_SERVER_NAME}  (직접 포트: http://${IP_ADDR}:${APP_PORT})"
fi
echo "=============================================================================="
