#!/usr/bin/env bash
set -euo pipefail

# ==============================================================================
# vendor/ 외부 소스 초기화 도우미
# - munt (LGPL-2.1+ / GPL-3.0+) 및 bento_ttymidi (MIT) 소스를 저장소에 내장
# - 원본 라이선스 파일(COPYING*, LICENSE*)은 항상 보존
# ==============================================================================

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
VENDOR_DIR="$REPO_DIR/vendor"

MODE="copy"
PRUNE=0

usage() {
  cat <<EOF
사용법: $0 [옵션]

옵션:
  --mode copy     얕은 클론 후 .git 제거하여 vendor/에 배치 (기본값)
  --mode subtree  git subtree add --squash 로 vendor/에 병합 (git 커밋 필요)
  --prune         copy 모드에서 미사용 Windows/Qt/DOSBox/FreeBSD 디렉터리 정리
                  (원본 라이선스 및 README 파일은 항상 유지)
  -h, --help      도움말 표시
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --mode)   MODE="${2:?모드를 지정하세요 (copy|subtree)}"; shift ;;
    --prune)  PRUNE=1 ;;
    -h|--help) usage; exit 0 ;;
    *)        echo "[!] 알 수 없는 옵션: $1"; usage; exit 1 ;;
  esac
  shift
done

MUNT_URL="https://github.com/munt/munt.git"
TTYMIDI_URL="https://github.com/terioto/bento_ttymidi.git"

cd "$REPO_DIR"

if [ "$MODE" = "subtree" ]; then
  if ! git rev-parse --verify HEAD >/dev/null 2>&1; then
    echo "[!] subtree 모드는 최소 1개의 초기 커밋이 있어야 합니다."
    echo "    먼저 'git init && git add . && git commit -m \"Initial commit\"'을 실행하세요."
    exit 1
  fi
  echo "=== git subtree로 외부 소스 병합 ==="
  git subtree add --prefix=vendor/munt "$MUNT_URL" master --squash
  git subtree add --prefix=vendor/bento_ttymidi "$TTYMIDI_URL" master --squash
  echo "완료! 추후 업데이트: git subtree pull --prefix=vendor/munt $MUNT_URL master --squash"
  exit 0
fi

if [ "$MODE" != "copy" ]; then
  echo "[!] 지원하지 않는 모드: $MODE (copy 또는 subtree)"
  exit 1
fi

mkdir -p "$VENDOR_DIR"
rm -rf "$VENDOR_DIR/munt" "$VENDOR_DIR/bento_ttymidi"

echo "=== 1. munt 클론 ==="
git clone --depth 1 "$MUNT_URL" "$VENDOR_DIR/munt"
MUNT_REV="$(git -C "$VENDOR_DIR/munt" rev-parse HEAD)"

echo "=== 2. bento_ttymidi 클론 ==="
git clone --depth 1 "$TTYMIDI_URL" "$VENDOR_DIR/bento_ttymidi"
TTY_REV="$(git -C "$VENDOR_DIR/bento_ttymidi" rev-parse HEAD)"

# 중첩 .git 제거 (서브모듈 오인 방지)
rm -rf "$VENDOR_DIR/munt/.git" "$VENDOR_DIR/bento_ttymidi/.git"

if [ "$PRUNE" -eq 1 ]; then
  echo "=== 3. 미사용 플랫폼 디렉터리 정리 (라이선스 파일 유지) ==="
  rm -rf \
    "$VENDOR_DIR/munt/mt32emu_qt" \
    "$VENDOR_DIR/munt/mt32emu_win32drv" \
    "$VENDOR_DIR/munt/mt32emu_win32drv_setup" \
    "$VENDOR_DIR/munt/DOSBox-mt32-patch" \
    "$VENDOR_DIR/munt/FreeBSD"
fi

cat <<EOF > "$REPO_DIR/VERSIONS.txt"
# Vendored upstream commit snapshots
# Generated: $(date -Iseconds)
munt: $MUNT_REV ($MUNT_URL)
bento_ttymidi: $TTY_REV ($TTYMIDI_URL)
EOF

echo ""
echo "완료되었습니다!"
echo " - vendor/munt          : $MUNT_REV"
echo " - vendor/bento_ttymidi : $TTY_REV"
echo " - 기록 파일            : VERSIONS.txt"
