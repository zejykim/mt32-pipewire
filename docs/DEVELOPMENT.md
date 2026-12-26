# Development & Packaging Guide (`mt32-pipewire`)

이 문서는 `mt32-pipewire` **v1.1.0** 기준 저장소 구조, `vendor/` 오프라인 소스 관리, 3패키지 Debian `.deb` 설계(`/srv/mt32-pipewire`), `midi-ctl` JSON API 스펙, 로컬 빌드 및 GitHub Actions 자동 릴리즈 절차를 정리합니다.

> 사용자 설치·운용 안내는 [README.md](../README.md), 유지보수 불변 조건 및 Gotchas는 [AGENTS.md](../AGENTS.md), 릴리즈 변경 이력은 [CHANGELOG.md](../CHANGELOG.md)를 참고하세요.

---

## 1. 저장소 구조

```text
mt32-pipewire/
├── .github/workflows/release.yml   # v*.*.* 태그 푸시 시 amd64/arm64 .deb 빌드 → GitHub Releases
├── docs/DEVELOPMENT.md             # 개발·패키징·연동 가이드 (본 문서)
├── midi-dashboard/                 # Go 1.24 stdlib-only 웹 대시보드 (embed.FS 정적 에셋 내장)
│   ├── cmd/midi-dashboard/         # 서버 진입점 및 HTTP 계약 테스트
│   ├── internal/config/            # 환경변수/플래그 설정 로더
│   ├── internal/midi/              # midi-ctl 실행, 자산 관리, MIDI 재생, 피어 감지, 시스템 API
│   ├── internal/platform/          # PBKDF2 인증, ExecRunner, 원자적 파일 쓰기, HTTP 유틸
│   └── static/                     # Vue 3.5.13 + Tailwind CDN + Lucide 0.469.0 UI
├── packaging/
│   ├── core/                       # mt32-pipewire-core 패키지 파일 트리
│   ├── hat/                        # mt32-pipewire-hat 패키지 파일 트리
│   └── web/                        # mt32-pipewire-web 패키지 파일 트리
├── scripts/init-vendor.sh          # vendor/munt, vendor/bento_ttymidi 초기화 도우미
├── tests/                          # Python unittest 스위트 (midi-ctl, midi-panel, auto-connect, packaging)
├── build-mt32-pipewire.sh          # .deb 패키지 빌더 (core / hat / web)
├── install.sh                      # 통합 설치 스크립트 (포트 점검 + Nginx 선택 연동)
├── uninstall.sh                    # 제거 스크립트 (기본 데이터 보존, --purge-data 지원)
├── setup-nginx.sh                  # Nginx 리버스 프록시 설정 (단독/다중 서비스 공존 자동 판별)
├── .gitignore                      # ROM/SF2/MIDI/빌드 산출물/비밀 파일 차단
├── README.md                       # 사용자 설치·운용 가이드
├── AGENTS.md                       # 개발자 및 AI 에이전트용 유지보수 컨텍스트
├── CHANGELOG.md                    # 릴리즈 버전별 변경 이력
├── LICENSE                         # GNU AGPL-3.0 (AGPL-3.0-only, 자체 코드)
└── THIRD_PARTY_LICENSES.md         # 서드파티 라이선스 및 상표권 고지
```

---

## 2. 3패키지 설계 및 설치 경로 (`/srv/mt32-pipewire`)

### ① `mt32-pipewire-core` (`amd64` / `arm64` / `armhf`)

| 설치 경로 | 설명 |
| :--- | :--- |
| `/srv/mt32-pipewire/lib/libmt32emu.so*` | Munt MT-32/CM-32L 공유 라이브러리 (`/etc/ld.so.conf.d/mt32-pipewire.conf` 등록) |
| `/srv/mt32-pipewire/bin/mt32d` | 헤드리스 ALSA 시퀀서 데몬 (`-d pipewire`) |
| `/srv/mt32-pipewire/bin/run-munt.sh` | SHA-1 해시/파일명 폴백으로 ROM 세트를 판별해 `$XDG_RUNTIME_DIR/mt32-pipewire-roms/`에 스테이징 후 `mt32d` 실행 |
| `/srv/mt32-pipewire/bin/run-fluidsynth.sh` | `/var/lib/fluidsynth/current.sf2` 링크를 해석해 동반 `<이름>.cfg`를 `-o synth.*` 옵션으로 변환·전달 |
| `/srv/mt32-pipewire/bin/midi-auto-connect.sh` | `Midi Through(14:0)` 및 하드웨어 MIDI 입력 포트를 활성 신디사이저로 2초 주기 자동 연결 |
| `/srv/mt32-pipewire/bin/configure-pipewire-rates.sh` | 기존 PipeWire 샘플레이트 설정과 `{44100, 48000}`을 병합해 `/etc/pipewire/pipewire.conf.d/10-mt32-pipewire.conf` 생성 |
| `/srv/mt32-pipewire/bin/update-mt32-pipewire.sh` | GitHub Releases 최신 버전 확인, `SHA256SUMS-<arch>.txt` 검증, `apt-get` 무인 업그레이드 및 활성 서비스 재시작 |
| `/srv/mt32-pipewire/bin/midi-ctl` | 공용 제어 CLI (`/usr/local/bin/midi-ctl` 심볼릭 링크 제공) |
| `/srv/mt32-pipewire/uninstall.sh` | 패키지 제거 스크립트 |
| `/usr/lib/systemd/user/{mt32-fluidsynth,munt,midi-auto-connect}.service` | 사용자 스코프 systemd 유닛 (`--global enable` + `loginctl enable-linger`) |
| `/etc/mt32-pipewire/fluidsynth.env` | FluidSynth 샘플레이트/버퍼/추가 옵션 (`conffiles` 보호) |
| `/etc/sudoers.d/mt32-pipewire-update` | `%audio` 그룹에 `update-mt32-pipewire.sh --apply`/`--apply-bg` 고정 인자만 `NOPASSWD` 허용 (`visudo -cf` 검증 후 설치) |
| `/etc/security/limits.d/99-mt32-pipewire-realtime.conf` | `@audio` 그룹 실시간 우선순위 설정 |

### ② `mt32-pipewire-hat` (`arm64` / `armhf`, `mt32-pipewire-core` 의존)

| 설치 경로 | 설명 |
| :--- | :--- |
| `/srv/mt32-pipewire/bin/bento_ttymidi` | GPIO 14/15 UART (`/dev/ttyAMA0`, 31,250 baud) ↔ ALSA 시퀀서 브리지 |
| `/srv/mt32-pipewire/bin/midi-panel.py` | PyPI 의존성 없는 `smbus2`+`PIL` OLED(`SSD1306`/`SH1106`) 및 `gpiozero` 제어 패널 (실시간 레벨 바 & MT-32 LCD SysEx 포함) |
| `/etc/mt32-pipewire/hat.conf` | `CONTROL_SCHEME`, `OLED_DRIVER`, `OLED_HEIGHT`, `OLED_ROTATE`, `OLED_VISUALIZER`, I2C/GPIO 설정 (`conffiles` 보호) |
| `/usr/lib/systemd/user/{uart-midi,midi-panel}.service` | 사용자 스코프 HAT 서비스 (`midi-panel.service`는 `WorkingDirectory=%t`, `GPIOZERO_PIN_FACTORY=lgpio` 유지) |

### ③ `mt32-pipewire-web` (`amd64` / `arm64` / `armhf`, `mt32-pipewire-core` 의존)

| 설치 경로 | 설명 |
| :--- | :--- |
| `/srv/mt32-pipewire/bin/midi-dashboard` | Go 정적 바이너리 웹 서버 (기본 포트 `8080`, `embed.FS` 내장) |
| `/srv/mt32-pipewire/setup-nginx.sh` | Nginx 리버스 프록시 단독/공존 설정 스크립트 |
| `/etc/mt32-pipewire/web.env` | 시스템 기본 호스트/포트 설정 (`~/.config/mt32-pipewire/web.env`가 우선) |
| `/usr/lib/systemd/user/midi-dashboard.service` | 사용자 스코프 웹 대시보드 유닛 (`ExecStopPost`로 `web.json` 정리) |

---

## 3. `midi-ctl` JSON API & 피어 감지 스펙

### 상태 조회 (`midi-ctl status --json`)

```json
{
  "engine": "mt32",
  "soundfont": "FluidR3_GM.sf2",
  "volume": 85,
  "muted": false,
  "sink": "Built-in Audio Stereo",
  "ip": "<SERVER_IP>",
  "roms_ready": true,
  "rom_set": "cm32l",
  "rom_set_label": "CM-32L v1.02",
  "midi_enabled": true,
  "last_engine": "mt32",
  "auto_connect": true,
  "panel_installed": true,
  "panel_enabled": true,
  "panel_active": true,
  "uart_installed": true,
  "uart_enabled": true,
  "uart_active": true,
  "uart_device_present": true
}
```

### 추가 JSON 출력 서브커맨드

| 명령어 | 출력 내용 |
| :--- | :--- |
| `midi-ctl service status --json` | `midi`, `panel`, `uart`별 `installed`/`enabled`/`active` 상태 |
| `midi-ctl rom sets --json` | 사용 가능한 ROM 세트 배열 (`id`, `label`, `short`, `control`, `pcm`, `active`) |
| `midi-ctl sf2 list --json` | 감지된 SoundFont 파일명 배열 (`.cfg`, `.txt`, `.md` 제외) |
| `midi-ctl sink list --json` | PipeWire 출력 Sink 배열 (`id`, `name`, `default`) |
| `midi-ctl midi list --json` | ALSA 시퀀서 `inputs` / `outputs` 포트 배열 |
| `midi-ctl update check --json` | GitHub Releases 최신 버전 확인 결과 (`current_version`, `latest_version`, `update_available`, `supported`, `installed_packages` 등) |
| `midi-ctl update status --json` | 백그라운드 업데이트 진행 상태 JSON |

### 피어 대시보드 런타임 파일 (`$XDG_RUNTIME_DIR/mt32-pipewire/web.json`)

```json
{
  "port": 8080,
  "nginx_port": 0,
  "pid": 12345
}
```

- `midi-dashboard` 시작 시 원자적으로 생성하고, 종료 시(및 `ExecStopPost`) 삭제합니다.
- 외부 명령 폴링 없이 파일 존재 여부와 `pid` 생존(`kill(pid, 0)`)만으로 피어 대시보드(`music-dashboard` 등)가 상태를 즉시 감지할 수 있습니다.

---

## 4. `vendor/` 초기화 및 로컬 빌드

```bash
# 오프라인 vendor/ 소스 준비 (원본 라이선스 파일 유지)
./scripts/init-vendor.sh --prune

# 패키지 빌드 예시 (Debian/Ubuntu)
sudo ./build-mt32-pipewire.sh --all --version 1.1.0
sudo ./build-mt32-pipewire.sh --core-only --version 1.1.0
sudo ./build-mt32-pipewire.sh --hat-only --version 1.1.0
sudo ./build-mt32-pipewire.sh --web-only --web-bin /path/to/midi-dashboard --version 1.1.0
```

---

## 5. 릴리즈 배포 (GitHub Actions 자동화)

`.github/workflows/release.yml`은 일반 `push`에서는 실행되지 않고 **`v*.*.*` 태그 푸시** 또는 `workflow_dispatch` 시에만 동작합니다.

- `ubuntu-24.04` (`amd64`) 및 `ubuntu-24.04-arm` (`arm64`)에서 Go 1.24 정적 바이너리를 빌드한 뒤 `debian:bookworm` 컨테이너에서 `.deb`를 컴파일합니다.
- Actions 아티팩트 스토리지 대신 GitHub Releases에 직접 첨부합니다.

```bash
git tag v1.1.0
git push origin v1.1.0
```

릴리즈 첨부 파일:
- `mt32-pipewire-core_1.1.0_amd64.deb`, `mt32-pipewire-web_1.1.0_amd64.deb`, `SHA256SUMS-amd64.txt`
- `mt32-pipewire-core_1.1.0_arm64.deb`, `mt32-pipewire-hat_1.1.0_arm64.deb`, `mt32-pipewire-web_1.1.0_arm64.deb`, `SHA256SUMS-arm64.txt`
