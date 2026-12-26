#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# mt32-pipewire Debian Package Builder
# - mt32-pipewire-core : x86_64 / ARM 공용 (Munt + FluidSynth + PipeWire + midi-ctl)
# - mt32-pipewire-hat  : Raspberry Pi HAT 애드온 (UART MIDI + OLED + GPIO)
# - mt32-pipewire-web  : Midi Dashboard 웹 인터페이스 (Go 정적 바이너리)
# ==============================================================================

PKG_VER="1.1.0"
PKG_MAINTAINER="${PKG_MAINTAINER:-mt32-pipewire contributors <noreply@github.com>}"
ARCH=""
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
OUT_DIR="$(pwd)"
VENDOR_DIR="$SCRIPT_DIR/vendor"
PACKAGING_DIR="$SCRIPT_DIR/packaging"
WEB_DIR="$SCRIPT_DIR/midi-dashboard"
INSTALL_DIR="/srv/mt32-pipewire"

BUILD_CORE=1
BUILD_HAT=""
BUILD_WEB=1
WEB_BIN=""
AUTO_FETCH=0
SKIP_APT=0

usage() {
  cat <<EOF
사용법: sudo $0 [옵션]

옵션:
  --core-only     공용 코어 패키지(mt32-pipewire-core)만 빌드
  --hat-only      라즈베리파이 HAT 애드온(mt32-pipewire-hat)만 빌드
  --web-only      웹 대시보드(mt32-pipewire-web)만 빌드
  --no-web        웹 대시보드 패키지 빌드 제외
  --all           아키텍처와 무관하게 core + hat + web 모두 빌드
  --web-bin PATH  사전 빌드된 midi-dashboard 정적 바이너리 경로 지정
  --arch ARCH     타깃 아키텍처 지정 (기본값: dpkg --print-architecture)
  --fetch         vendor/ 디렉터리가 없을 때 GitHub에서 소스를 받아 vendor/에 저장
  --no-apt        apt-get 의존성 설치 단계 건너뛰기 (미리 설치된 CI/컨테이너용)
  --version V     패키지 버전 지정 (기본값: $PKG_VER)
  -h, --help      도움말 표시

환경 변수:
  PKG_MAINTAINER  DEBIAN/control Maintainer 필드 지정
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --core-only) BUILD_CORE=1; BUILD_HAT=0; BUILD_WEB=0 ;;
    --hat-only)  BUILD_CORE=0; BUILD_HAT=1; BUILD_WEB=0 ;;
    --web-only)  BUILD_CORE=0; BUILD_HAT=0; BUILD_WEB=1 ;;
    --no-web)    BUILD_WEB=0 ;;
    --all)       BUILD_CORE=1; BUILD_HAT=1; BUILD_WEB=1 ;;
    --web-bin)   WEB_BIN="${2:?바이너리 경로를 지정하세요}"; shift ;;
    --arch)      ARCH="${2:?아키텍처를 지정하세요}"; shift ;;
    --fetch)     AUTO_FETCH=1 ;;
    --no-apt)    SKIP_APT=1 ;;
    --version)   PKG_VER="${2:?버전을 지정하세요}"; shift ;;
    -h|--help)   usage; exit 0 ;;
    *)           echo "[!] 알 수 없는 옵션: $1"; usage; exit 1 ;;
  esac
  shift
done

if [ -z "$ARCH" ]; then
  if ! command -v dpkg >/dev/null 2>&1; then
    echo "[!] dpkg 명령을 찾을 수 없습니다. Debian/Ubuntu 환경에서 실행하거나 --arch를 지정하세요." >&2
    exit 1
  fi
  ARCH="$(dpkg --print-architecture)"
fi

# 기본값: ARM(arm64/armhf)은 core + hat + web, x86_64(amd64) 등은 core + web
if [ -z "$BUILD_HAT" ]; then
  case "$ARCH" in
    arm64|armhf) BUILD_HAT=1 ;;
    *)           BUILD_HAT=0 ;;
  esac
fi

if [ "$EUID" -ne 0 ]; then
  echo "[!] 루트 권한(sudo)으로 실행해야 합니다." >&2
  exit 1
fi

verify_packaging_files() {
  local base="$1"
  shift
  local rel
  for rel in "$@"; do
    if [ ! -f "$base/$rel" ]; then
      echo "[!] 패키징 파일이 없습니다: $base/$rel" >&2
      exit 1
    fi
  done
}

verify_packaging_tree() {
  if [ "$BUILD_CORE" -eq 1 ]; then
    verify_packaging_files "$PACKAGING_DIR/core" \
      "DEBIAN/conffiles" \
      "DEBIAN/postinst" \
      "DEBIAN/prerm" \
      "DEBIAN/postrm" \
      "etc/ld.so.conf.d/mt32-pipewire.conf" \
      "etc/security/limits.d/99-mt32-pipewire-realtime.conf" \
      "etc/mt32-pipewire/fluidsynth.env" \
      "usr/lib/systemd/user/mt32-fluidsynth.service" \
      "usr/lib/systemd/user/munt.service" \
      "usr/lib/systemd/user/midi-auto-connect.service" \
      "srv/mt32-pipewire/bin/configure-pipewire-rates.sh" \
      "srv/mt32-pipewire/bin/run-fluidsynth.sh" \
      "srv/mt32-pipewire/bin/run-munt.sh" \
      "srv/mt32-pipewire/bin/midi-auto-connect.sh" \
      "srv/mt32-pipewire/bin/update-mt32-pipewire.sh" \
      "srv/mt32-pipewire/bin/midi-ctl"
    if [ ! -f "$SCRIPT_DIR/uninstall.sh" ]; then
      echo "[!] 패키징 파일이 없습니다: $SCRIPT_DIR/uninstall.sh" >&2
      exit 1
    fi
    if [ ! -f "$SCRIPT_DIR/LICENSE" ]; then
      echo "[!] 패키징 파일이 없습니다: $SCRIPT_DIR/LICENSE" >&2
      exit 1
    fi
    if [ ! -f "$SCRIPT_DIR/THIRD_PARTY_LICENSES.md" ]; then
      echo "[!] 패키징 파일이 없습니다: $SCRIPT_DIR/THIRD_PARTY_LICENSES.md" >&2
      exit 1
    fi
  fi
  if [ "$BUILD_HAT" -eq 1 ]; then
    verify_packaging_files "$PACKAGING_DIR/hat" \
      "DEBIAN/conffiles" \
      "DEBIAN/postinst" \
      "DEBIAN/prerm" \
      "etc/mt32-pipewire/hat.conf" \
      "usr/lib/systemd/user/uart-midi.service" \
      "usr/lib/systemd/user/midi-panel.service" \
      "srv/mt32-pipewire/bin/midi-panel.py"
    if [ ! -f "$SCRIPT_DIR/LICENSE" ]; then
      echo "[!] 패키징 파일이 없습니다: $SCRIPT_DIR/LICENSE" >&2
      exit 1
    fi
  fi
  if [ "$BUILD_WEB" -eq 1 ]; then
    verify_packaging_files "$PACKAGING_DIR/web" \
      "DEBIAN/conffiles" \
      "DEBIAN/postinst" \
      "DEBIAN/prerm" \
      "etc/mt32-pipewire/web.env" \
      "usr/lib/systemd/user/midi-dashboard.service"
    if [ ! -f "$SCRIPT_DIR/setup-nginx.sh" ]; then
      echo "[!] 패키징 파일이 없습니다: $SCRIPT_DIR/setup-nginx.sh" >&2
      exit 1
    fi
    if [ ! -f "$SCRIPT_DIR/LICENSE" ]; then
      echo "[!] 패키징 파일이 없습니다: $SCRIPT_DIR/LICENSE" >&2
      exit 1
    fi
  fi
}

verify_packaging_tree

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "$WORK_DIR"' EXIT

echo "=========================================================="
echo " mt32-pipewire 패키지 빌더"
echo "  - 버전     : $PKG_VER"
echo "  - 아키텍처 : $ARCH"
echo "  - 대상     : core=$BUILD_CORE, hat=$BUILD_HAT, web=$BUILD_WEB"
echo "=========================================================="

if [ "$SKIP_APT" -eq 0 ] && { [ "$BUILD_CORE" -eq 1 ] || [ "$BUILD_HAT" -eq 1 ]; }; then
  echo "=== 1. 빌드 의존성 확인 ==="
  export DEBIAN_FRONTEND=noninteractive
  apt-get update
  apt-get install -y --no-install-recommends \
    build-essential cmake pkg-config libasound2-dev git ca-certificates
else
  echo "=== 1. 빌드 의존성 설치 건너뜀 ==="
fi

echo "=== 2. 로컬 vendor/ 소스 확인 ==="
ensure_vendor() {
  local name="$1"
  local url="$2"
  local dest="$VENDOR_DIR/$name"

  if [ -d "$dest" ] && [ -n "$(ls -A "$dest" 2>/dev/null || true)" ]; then
    echo " -> 로컬 소스 사용 (오프라인): $dest"
    return 0
  fi

  if [ "$AUTO_FETCH" -eq 1 ]; then
    echo " -> $dest 없음. --fetch 옵션으로 GitHub에서 소스 확보 중..."
    mkdir -p "$VENDOR_DIR"
    git clone --depth 1 "$url" "$dest"
    local rev
    rev="$(git -C "$dest" rev-parse HEAD)"
    echo "$name: $rev ($(date -Iseconds))" >> "$SCRIPT_DIR/VERSIONS.txt"
    rm -rf "$dest/.git"
    if [ -n "${SUDO_USER:-}" ]; then
      chown -R "$SUDO_USER:$SUDO_USER" "$VENDOR_DIR" "$SCRIPT_DIR/VERSIONS.txt" 2>/dev/null || true
    fi
  else
    echo "[!] 로컬 소스가 없습니다: $dest" >&2
    echo "    먼저 './scripts/init-vendor.sh'를 실행하거나 '--fetch' 옵션을 붙여 실행하세요." >&2
    exit 1
  fi
}

if [ "$BUILD_CORE" -eq 1 ]; then
  ensure_vendor "munt" "https://github.com/munt/munt.git"
fi
if [ "$BUILD_HAT" -eq 1 ]; then
  ensure_vendor "bento_ttymidi" "https://github.com/terioto/bento_ttymidi.git"
fi

# ==============================================================================
# 패키지 1: mt32-pipewire-core (x86_64 / ARM 공용)
# ==============================================================================
build_core_package() {
  local PKG_NAME="mt32-pipewire-core"
  local OUT_DEB="$OUT_DIR/${PKG_NAME}_${PKG_VER}_${ARCH}.deb"
  local SRC_MUNT="$WORK_DIR/munt"
  local STAGE="$WORK_DIR/stage-core"
  local PKG_DIR="$WORK_DIR/pkg-core"
  local ASSETS="$PACKAGING_DIR/core"

  echo ""
  echo "=== [CORE] libmt32emu + mt32d 컴파일 ==="
  cp -a "$VENDOR_DIR/munt" "$SRC_MUNT"

  cmake -S "$SRC_MUNT/mt32emu" -B "$WORK_DIR/munt-build" \
    -DCMAKE_BUILD_TYPE=Release \
    -DCMAKE_INSTALL_PREFIX="$INSTALL_DIR" \
    -DCMAKE_INSTALL_LIBDIR=lib \
    -DBUILD_SHARED_LIBS=ON \
    -Dlibmt32emu_SHARED=ON
  cmake --build "$WORK_DIR/munt-build" -j"$(nproc)"
  cmake --install "$WORK_DIR/munt-build" --prefix "$STAGE$INSTALL_DIR"

  # 업스트림 Makefile의 CFLAGS/CXXFLAGS 덮어쓰기와 무관하게 스테이징 헤더/라이브러리 참조
  CPLUS_INCLUDE_PATH="$STAGE$INSTALL_DIR/include${CPLUS_INCLUDE_PATH:+:$CPLUS_INCLUDE_PATH}" \
  C_INCLUDE_PATH="$STAGE$INSTALL_DIR/include${C_INCLUDE_PATH:+:$C_INCLUDE_PATH}" \
  LIBRARY_PATH="$STAGE$INSTALL_DIR/lib${LIBRARY_PATH:+:$LIBRARY_PATH}" \
  make -C "$SRC_MUNT/mt32emu_alsadrv" mt32d

  echo "=== [CORE] 패키지 트리 구성 ==="
  mkdir -p \
    "$PKG_DIR/DEBIAN" \
    "$PKG_DIR$INSTALL_DIR/bin" \
    "$PKG_DIR$INSTALL_DIR/lib" \
    "$PKG_DIR/usr/local/bin" \
    "$PKG_DIR/usr/lib/systemd/user" \
    "$PKG_DIR/usr/share/doc/$PKG_NAME/munt" \
    "$PKG_DIR/etc/mt32-pipewire" \
    "$PKG_DIR/etc/security/limits.d" \
    "$PKG_DIR/etc/ld.so.conf.d"

  cp -a "$STAGE$INSTALL_DIR/lib"/libmt32emu.so* "$PKG_DIR$INSTALL_DIR/lib/"
  install -m 755 "$SRC_MUNT/mt32emu_alsadrv/mt32d" "$PKG_DIR$INSTALL_DIR/bin/mt32d"

  install -m 644 "$SCRIPT_DIR/THIRD_PARTY_LICENSES.md" "$PKG_DIR$INSTALL_DIR/THIRD_PARTY_LICENSES.md"
  install -m 644 "$SCRIPT_DIR/THIRD_PARTY_LICENSES.md" "$PKG_DIR/usr/share/doc/$PKG_NAME/THIRD_PARTY_LICENSES.md"

  local munt_lic_count=0
  local lic_file rel_lic
  while IFS= read -r lic_file; do
    rel_lic="${lic_file#"$SRC_MUNT"/}"
    mkdir -p "$PKG_DIR/usr/share/doc/$PKG_NAME/munt/$(dirname "$rel_lic")"
    install -m 644 "$lic_file" "$PKG_DIR/usr/share/doc/$PKG_NAME/munt/$rel_lic"
    munt_lic_count=$((munt_lic_count + 1))
  done < <(find "$SRC_MUNT" -type f \( -iname 'COPYING*' -o -iname 'LICENSE*' \) | sort)
  if [ "$munt_lic_count" -eq 0 ]; then
    echo "[!] Munt 원본 라이선스 파일(COPYING*)을 찾을 수 없습니다: $SRC_MUNT" >&2
    exit 1
  fi

  {
    cat <<'EOF'
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: mt32-pipewire
Source: https://github.com/zejykim/mt32-pipewire

Files: *
Copyright: 2026 Kim Jinyoung
License: AGPL-3.0-only
EOF
    printf '\n'
    cat "$SCRIPT_DIR/LICENSE"
    cat <<'EOF'

Files: /srv/mt32-pipewire/lib/libmt32emu.so*
License: LGPL-2.1-or-later
Comment: Built from Munt (mt32emu) vendored in vendor/munt/.
 Upstream: https://github.com/munt/munt
 Corresponding source: https://github.com/zejykim/mt32-pipewire (vendor/munt/)
 Full original license texts are installed in /usr/share/doc/mt32-pipewire-core/munt/.

Files: /srv/mt32-pipewire/bin/mt32d
License: GPL-3.0-or-later
Comment: Built from Munt (mt32emu_alsadrv) vendored in vendor/munt/.
 Upstream: https://github.com/munt/munt
 Corresponding source: https://github.com/zejykim/mt32-pipewire (vendor/munt/)
 Full original license texts are installed in /usr/share/doc/mt32-pipewire-core/munt/.
EOF
  } > "$PKG_DIR/usr/share/doc/$PKG_NAME/copyright"
  chmod 644 "$PKG_DIR/usr/share/doc/$PKG_NAME/copyright"

  install -m 644 "$ASSETS/etc/ld.so.conf.d/mt32-pipewire.conf" "$PKG_DIR/etc/ld.so.conf.d/mt32-pipewire.conf"
  install -m 644 "$ASSETS/etc/security/limits.d/99-mt32-pipewire-realtime.conf" "$PKG_DIR/etc/security/limits.d/99-mt32-pipewire-realtime.conf"
  install -m 644 "$ASSETS/etc/mt32-pipewire/fluidsynth.env" "$PKG_DIR/etc/mt32-pipewire/fluidsynth.env"

  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/configure-pipewire-rates.sh" "$PKG_DIR$INSTALL_DIR/bin/configure-pipewire-rates.sh"
  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/run-fluidsynth.sh" "$PKG_DIR$INSTALL_DIR/bin/run-fluidsynth.sh"
  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/run-munt.sh" "$PKG_DIR$INSTALL_DIR/bin/run-munt.sh"
  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/midi-auto-connect.sh" "$PKG_DIR$INSTALL_DIR/bin/midi-auto-connect.sh"
  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/update-mt32-pipewire.sh" "$PKG_DIR$INSTALL_DIR/bin/update-mt32-pipewire.sh"
  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/midi-ctl" "$PKG_DIR$INSTALL_DIR/bin/midi-ctl"
  install -m 755 "$SCRIPT_DIR/uninstall.sh" "$PKG_DIR$INSTALL_DIR/uninstall.sh"
  ln -s "$INSTALL_DIR/bin/midi-ctl" "$PKG_DIR/usr/local/bin/midi-ctl"

  install -m 644 "$ASSETS/usr/lib/systemd/user/mt32-fluidsynth.service" "$PKG_DIR/usr/lib/systemd/user/mt32-fluidsynth.service"
  install -m 644 "$ASSETS/usr/lib/systemd/user/munt.service" "$PKG_DIR/usr/lib/systemd/user/munt.service"
  install -m 644 "$ASSETS/usr/lib/systemd/user/midi-auto-connect.service" "$PKG_DIR/usr/lib/systemd/user/midi-auto-connect.service"

  install -m 644 "$ASSETS/DEBIAN/conffiles" "$PKG_DIR/DEBIAN/conffiles"
  install -m 755 "$ASSETS/DEBIAN/postinst" "$PKG_DIR/DEBIAN/postinst"
  install -m 755 "$ASSETS/DEBIAN/prerm" "$PKG_DIR/DEBIAN/prerm"
  install -m 755 "$ASSETS/DEBIAN/postrm" "$PKG_DIR/DEBIAN/postrm"

  cat <<EOF > "$PKG_DIR/DEBIAN/control"
Package: $PKG_NAME
Version: $PKG_VER
Section: sound
Priority: optional
Architecture: $ARCH
Maintainer: $PKG_MAINTAINER
Depends: libasound2 | libasound2t64, alsa-utils, pipewire, pipewire-alsa, pipewire-pulse, wireplumber, rtkit, fluidsynth, fluid-soundfont-gm, fluid-soundfont-gs, curl, ca-certificates
Description: PipeWire MT-32 (Munt) and FluidSynth MIDI synthesizer core
 Linux core package providing precompiled Munt (mt32d), FluidSynth PipeWire
 wrapper, ALSA MIDI auto-router, and midi-ctl CLI. Works on both x86_64 PCs
 (USB-MIDI / local emulators) and Raspberry Pi.
EOF

  chmod 755 "$PKG_DIR/DEBIAN"
  dpkg-deb --root-owner-group --build "$PKG_DIR" "$OUT_DEB"
  [ -n "${SUDO_USER:-}" ] && chown "$SUDO_USER:$SUDO_USER" "$OUT_DEB"
  echo " -> 생성 완료: $OUT_DEB"
}

# ==============================================================================
# 패키지 2: mt32-pipewire-hat (라즈베리파이 HAT 전용 애드온)
# ==============================================================================
build_hat_package() {
  local PKG_NAME="mt32-pipewire-hat"
  local OUT_DEB="$OUT_DIR/${PKG_NAME}_${PKG_VER}_${ARCH}.deb"
  local SRC_TTY="$WORK_DIR/bento_ttymidi"
  local PKG_DIR="$WORK_DIR/pkg-hat"
  local ASSETS="$PACKAGING_DIR/hat"

  echo ""
  echo "=== [HAT] bento_ttymidi 컴파일 ==="
  cp -a "$VENDOR_DIR/bento_ttymidi" "$SRC_TTY"
  make -C "$SRC_TTY"

  local TTYMIDI_BIN
  TTYMIDI_BIN="$(find "$SRC_TTY" -maxdepth 2 -type f -executable \( -name "bento_ttymidi" -o -name "ttymidi" \) | head -n1)"
  if [ -z "$TTYMIDI_BIN" ]; then
    echo "[!] bento_ttymidi 실행 바이너리를 찾을 수 없습니다." >&2
    exit 1
  fi

  echo "=== [HAT] 패키지 트리 구성 ==="
  mkdir -p \
    "$PKG_DIR/DEBIAN" \
    "$PKG_DIR$INSTALL_DIR/bin" \
    "$PKG_DIR/usr/lib/systemd/user" \
    "$PKG_DIR/usr/share/doc/$PKG_NAME/bento_ttymidi" \
    "$PKG_DIR/etc/mt32-pipewire"

  install -m 755 "$TTYMIDI_BIN" "$PKG_DIR$INSTALL_DIR/bin/bento_ttymidi"

  local tty_lic_count=0
  local tty_lic_file tty_rel_lic
  while IFS= read -r tty_lic_file; do
    tty_rel_lic="${tty_lic_file#"$SRC_TTY"/}"
    mkdir -p "$PKG_DIR/usr/share/doc/$PKG_NAME/bento_ttymidi/$(dirname "$tty_rel_lic")"
    install -m 644 "$tty_lic_file" "$PKG_DIR/usr/share/doc/$PKG_NAME/bento_ttymidi/$tty_rel_lic"
    tty_lic_count=$((tty_lic_count + 1))
  done < <(find "$SRC_TTY" -type f \( -iname 'LICENSE*' -o -iname 'COPYING*' \) | sort)
  if [ "$tty_lic_count" -eq 0 ]; then
    echo "[!] bento_ttymidi 원본 라이선스 파일(LICENSE*)을 찾을 수 없습니다: $SRC_TTY" >&2
    exit 1
  fi

  {
    cat <<'EOF'
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: mt32-pipewire
Source: https://github.com/zejykim/mt32-pipewire

Files: *
Copyright: 2026 Kim Jinyoung
License: AGPL-3.0-only
EOF
    printf '\n'
    cat "$SCRIPT_DIR/LICENSE"
    cat <<'EOF'

Files: /srv/mt32-pipewire/bin/bento_ttymidi
License: MIT
Comment: Built from bento_ttymidi vendored in vendor/bento_ttymidi/.
 Upstream: https://github.com/terioto/bento_ttymidi
 Corresponding source: https://github.com/zejykim/mt32-pipewire (vendor/bento_ttymidi/)
 Full original license text is installed in /usr/share/doc/mt32-pipewire-hat/bento_ttymidi/.
EOF
  } > "$PKG_DIR/usr/share/doc/$PKG_NAME/copyright"
  chmod 644 "$PKG_DIR/usr/share/doc/$PKG_NAME/copyright"
  install -m 644 "$ASSETS/etc/mt32-pipewire/hat.conf" "$PKG_DIR/etc/mt32-pipewire/hat.conf"
  install -m 755 "$ASSETS/srv/mt32-pipewire/bin/midi-panel.py" "$PKG_DIR$INSTALL_DIR/bin/midi-panel.py"
  install -m 644 "$ASSETS/usr/lib/systemd/user/uart-midi.service" "$PKG_DIR/usr/lib/systemd/user/uart-midi.service"
  install -m 644 "$ASSETS/usr/lib/systemd/user/midi-panel.service" "$PKG_DIR/usr/lib/systemd/user/midi-panel.service"

  install -m 644 "$ASSETS/DEBIAN/conffiles" "$PKG_DIR/DEBIAN/conffiles"
  install -m 755 "$ASSETS/DEBIAN/postinst" "$PKG_DIR/DEBIAN/postinst"
  install -m 755 "$ASSETS/DEBIAN/prerm" "$PKG_DIR/DEBIAN/prerm"

  cat <<EOF > "$PKG_DIR/DEBIAN/control"
Package: $PKG_NAME
Version: $PKG_VER
Section: sound
Priority: optional
Architecture: $ARCH
Maintainer: $PKG_MAINTAINER
Depends: mt32-pipewire-core (= $PKG_VER), libasound2 | libasound2t64, i2c-tools, python3, python3-pil, python3-gpiozero, python3-smbus2
Description: Raspberry Pi HAT add-on for mt32-pipewire
 Adds UART DIN-MIDI bridge (bento_ttymidi), midi-uart0 boot overlay setup,
 and zero-pip SSD1306 OLED / GPIO rotary & button controller for
 chris-jh/mt32-pi-midi-hat on top of mt32-pipewire-core.
EOF

  chmod 755 "$PKG_DIR/DEBIAN"
  dpkg-deb --root-owner-group --build "$PKG_DIR" "$OUT_DEB"
  [ -n "${SUDO_USER:-}" ] && chown "$SUDO_USER:$SUDO_USER" "$OUT_DEB"
  echo " -> 생성 완료: $OUT_DEB"
}

# ==============================================================================
# 패키지 3: mt32-pipewire-web (Midi Dashboard Go 웹 대시보드)
# ==============================================================================
build_web_package() {
  local PKG_NAME="mt32-pipewire-web"
  local OUT_DEB="$OUT_DIR/${PKG_NAME}_${PKG_VER}_${ARCH}.deb"
  local PKG_DIR="$WORK_DIR/pkg-web"
  local ASSETS="$PACKAGING_DIR/web"
  local BIN_SRC="$WEB_BIN"

  echo ""
  echo "=== [WEB] midi-dashboard 바이너리 준비 ==="
  if [ -n "$BIN_SRC" ]; then
    if [ ! -f "$BIN_SRC" ]; then
      echo "[!] 지정한 --web-bin 파일을 찾을 수 없습니다: $BIN_SRC" >&2
      exit 1
    fi
    echo " -> 사전 빌드 바이너리 사용: $BIN_SRC"
  else
    if ! command -v go >/dev/null 2>&1; then
      echo "[!] Go 컴파일러가 없습니다. Go 1.24+를 설치하거나 --web-bin으로 사전 빌드된 바이너리를 지정하세요." >&2
      exit 1
    fi
    local GO_ARCH="$ARCH"
    if [ "$ARCH" = "armhf" ]; then
      GO_ARCH="arm"
    fi
    BIN_SRC="$WORK_DIR/midi-dashboard"
    echo " -> Go 정적 빌드 (linux/${GO_ARCH})"
    (
      cd "$WEB_DIR"
      CGO_ENABLED=0 GOOS=linux GOARCH="$GO_ARCH" \
        go build -trimpath -ldflags="-s -w -X midi-dashboard/internal/config.AppVersion=${PKG_VER}" -o "$BIN_SRC" ./cmd/midi-dashboard
    )
  fi

  echo "=== [WEB] 패키지 트리 구성 ==="
  mkdir -p \
    "$PKG_DIR/DEBIAN" \
    "$PKG_DIR$INSTALL_DIR/bin" \
    "$PKG_DIR/usr/lib/systemd/user" \
    "$PKG_DIR/usr/share/doc/$PKG_NAME" \
    "$PKG_DIR/etc/mt32-pipewire"

  install -m 755 "$BIN_SRC" "$PKG_DIR$INSTALL_DIR/bin/midi-dashboard"

  {
    cat <<'EOF'
Format: https://www.debian.org/doc/packaging-manuals/copyright-format/1.0/
Upstream-Name: mt32-pipewire
Source: https://github.com/zejykim/mt32-pipewire

Files: *
Copyright: 2026 Kim Jinyoung
License: AGPL-3.0-only
EOF
    printf '\n'
    cat "$SCRIPT_DIR/LICENSE"
    cat <<'EOF'

Comment: midi-dashboard is built with the Go standard library (BSD-3-Clause)
 and uses CDN-loaded frontend libraries (Vue.js MIT, Tailwind CSS MIT, Lucide Icons ISC).
 See /srv/mt32-pipewire/THIRD_PARTY_LICENSES.md for details.
EOF
  } > "$PKG_DIR/usr/share/doc/$PKG_NAME/copyright"
  chmod 644 "$PKG_DIR/usr/share/doc/$PKG_NAME/copyright"
  install -m 755 "$SCRIPT_DIR/setup-nginx.sh" "$PKG_DIR$INSTALL_DIR/setup-nginx.sh"
  install -m 644 "$ASSETS/etc/mt32-pipewire/web.env" "$PKG_DIR/etc/mt32-pipewire/web.env"
  install -m 644 "$ASSETS/usr/lib/systemd/user/midi-dashboard.service" "$PKG_DIR/usr/lib/systemd/user/midi-dashboard.service"

  install -m 644 "$ASSETS/DEBIAN/conffiles" "$PKG_DIR/DEBIAN/conffiles"
  install -m 755 "$ASSETS/DEBIAN/postinst" "$PKG_DIR/DEBIAN/postinst"
  install -m 755 "$ASSETS/DEBIAN/prerm" "$PKG_DIR/DEBIAN/prerm"

  cat <<EOF > "$PKG_DIR/DEBIAN/control"
Package: $PKG_NAME
Version: $PKG_VER
Section: web
Priority: optional
Architecture: $ARCH
Maintainer: $PKG_MAINTAINER
Depends: mt32-pipewire-core (= $PKG_VER)
Description: Midi Dashboard web UI for mt32-pipewire
 Zero-dependency Go web dashboard (port 8080 by default) for controlling
 MT-32/FluidSynth engines, SoundFonts, ROMs, PipeWire volume/sinks, and
 independent persistent ON/OFF toggles for MIDI, HAT panel, and UART MIDI.
EOF

  chmod 755 "$PKG_DIR/DEBIAN"
  dpkg-deb --root-owner-group --build "$PKG_DIR" "$OUT_DEB"
  [ -n "${SUDO_USER:-}" ] && chown "$SUDO_USER:$SUDO_USER" "$OUT_DEB"
  echo " -> 생성 완료: $OUT_DEB"
}

[ "$BUILD_CORE" -eq 1 ] && build_core_package
[ "$BUILD_HAT" -eq 1 ]  && build_hat_package
[ "$BUILD_WEB" -eq 1 ]  && build_web_package

echo ""
echo "=========================================================="
echo " 빌드 완료! 생성된 패키지 목록:"
ls -lh "$OUT_DIR"/mt32-pipewire-*_"${PKG_VER}_${ARCH}.deb" 2>/dev/null || true
echo "=========================================================="
