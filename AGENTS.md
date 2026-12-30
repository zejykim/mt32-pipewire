# AGENTS.md

`mt32-pipewire` 개발자 및 AI 에이전트용 유지보수 컨텍스트 문서입니다. 사용자 안내는 [README.md](README.md), 버전별 변경 이력은 [CHANGELOG.md](CHANGELOG.md)를 참고하세요.

---

## 1. 프로젝트 개요 및 기술 스택

- **핵심 목적**: 베어메탈 `mt32-pi`의 Roland MT-32(Munt) + FluidSynth 기능을 Debian / Raspberry Pi OS Lite + PipeWire 데몬 서비스로 패키징 (`core` / `hat` / `web` 3개 `.deb` 패키지, 설치 경로 `/srv/mt32-pipewire`).
- **셸 스크립트**: Bash 3.2+ 호환 (`midi-ctl`, `run-munt.sh`, `run-fluidsynth.sh`, `midi-auto-connect.sh`, `configure-pipewire-rates.sh`, `install.sh`, `uninstall.sh`, `setup-nginx.sh`).
- **HAT 패널 데몬**: Python 3 (`python3-smbus2`, `python3-pil`, `python3-gpiozero`, `python3-lgpio`) — PyPI 의존성 제로.
- **웹 대시보드 (`midi-dashboard`)**: Go 1.24 표준 라이브러리 전용(`CGO_ENABLED=0`, 외부 `go.mod` 의존성 없음), `embed.FS` 정적 에셋 내장, 프론트엔드 Vue 3.5.13 + Tailwind CSS Play CDN + Lucide 0.469.0 (`music-dashboard`와 웜 크림(라이트)/웜 에스프레소(다크) + 플랫 레드(`--hb-*`) 디자인 토큰 통일).

---

## 2. 구조 및 핵심 진입점

- `packaging/core/`: `mt32-pipewire-core` 패키지 소스
  - `srv/mt32-pipewire/bin/midi-ctl`: 모든 제어(엔진/서비스/ROM 세트/SF2/볼륨/Sink/MIDI 포트)의 단일 CLI 진입점.
  - `srv/mt32-pipewire/bin/run-munt.sh`: `/var/lib/munt/roms/`에서 SHA-1 + 파일명 폴백으로 `cm32l` / `mt32_old` / `mt32_new`를 판별해 `$XDG_RUNTIME_DIR/mt32-pipewire-roms/`에 스테이징 후 `mt32d` 실행.
  - `srv/mt32-pipewire/bin/run-fluidsynth.sh`: `/var/lib/fluidsynth/current.sf2` 심볼릭 링크를 해석해 동반 `<stem>.cfg` (`mt32-pi` 형식)를 FluidSynth `-o synth.*` 옵션으로 변환·전달.
  - `srv/mt32-pipewire/bin/midi-auto-connect.sh`: `Midi Through(14:0)` 및 하드웨어 입력 포트(`>=16`, `aseqdump`/`PipeWire`/신디사이저 제외)를 활성 신디사이저(`MT-32`/`FLUID Synth`)로 2초 주기 자동 연결.
  - `srv/mt32-pipewire/bin/configure-pipewire-rates.sh`: 기존 시스템·사용자 PipeWire 클럭 설정을 읽어 `{44100, 48000}`과 병합해 `/etc/pipewire/pipewire.conf.d/10-mt32-pipewire.conf` 생성.
  - `srv/mt32-pipewire/bin/update-mt32-pipewire.sh`: GitHub Releases 버전 확인, `SHA256SUMS-<arch>.txt` 검증, `apt-get` 무인 업그레이드 및 활성 서비스 재시작 (`--apply-bg`는 `systemd-run` 분리 실행).
- `packaging/hat/`: `mt32-pipewire-hat` 패키지 소스 (`midi-panel.py`, `hat.conf`, `uart-midi.service`, `midi-panel.service`).
- `packaging/web/`: `mt32-pipewire-web` 패키지 소스 (`web.env`, `midi-dashboard.service`).
- `midi-dashboard/`: Go 웹 서버 (`cmd/midi-dashboard/main.go`, `internal/config/config.go`, `internal/midi/{manager,handler,system,update,favicon,proc_unix,proc_other}.go`, `internal/platform/{auth,exec,http,fs}.go`, `static/`).
- `build-mt32-pipewire.sh`, `install.sh`, `uninstall.sh`, `setup-nginx.sh`: 패키징 및 설치·제거·Nginx 리버스 프록시 스크립트.
- `tests/`: Python `unittest` 스위트 (`test_midi_ctl.py`, `test_midi_panel.py`, `test_midi_auto_connect.py`, `test_packaging_scripts.py`, `test_update_script.py`).

### 핵심 실행·데이터 흐름
- `midi-dashboard` → `midi-ctl` 서브프로세스 → 사용자 `systemd` / `wpctl` / `aconnect`.
- MIDI 재생(웹 `aplaymidi` 또는 CLI): `Midi Through(14:0)` → 활성 신디사이저(`MT-32:0` / `FLUID Synth:0`) + `midi-panel.py`의 `aseqdump` 모니터(레벨 바 & MT-32 LCD SysEx) 동시 분배.
- 피어 대시보드 연동: `$XDG_RUNTIME_DIR/mt32-pipewire/web.json`을 시작 시 원자적 기록, 종료 시(`ExecStopPost`) 삭제. `$XDG_RUNTIME_DIR/music-dashboard/web.json` 존재 시 fast-path로 즉시 읽고, 없을 때만 시작 시 1회 `systemctl`/`ss` 폴백 확인(30초 유예).

---

## 3. 핵심 설계 원칙 및 제약사항

- **사용자 스코프 systemd 통일**: 모든 유닛(`mt32-fluidsynth`, `munt`, `midi-auto-connect`, `midi-panel`, `uart-midi`, `midi-dashboard`)은 `/usr/lib/systemd/user/`에 배치하며 `loginctl enable-linger`로 부팅 시 기동. Debian 13 `fluidsynth` 패키지와의 충돌 방지를 위해 유닛명은 `mt32-fluidsynth.service`를 사용.
- **상태 영속화(`state.env`) 및 전원 연동 불변 조건**: `~/.config/mt32-pipewire/state.env`에 `LAST_ENGINE`, `ROM_SET`, `LAST_PANEL`, `LAST_UART` 4개 키를 항상 원자적으로 함께 저장. `MIDI 구동 OFF` 시 직전 HAT/UART 상태를 저장한 뒤(`was_off == 0`일 때만 스냅샷) 5개 서비스를 함께 중지·마스킹하고, `MIDI 구동 ON` 시 이전 엔진과 켜져 있던 HAT/UART만 복구.
- **`midi-panel.service` 쓰기 가능 CWD**: `python3-lgpio`가 notify pipe(`.lgd-nfy*`)를 CWD에 생성하므로 `WorkingDirectory=%t` 및 `Environment=GPIOZERO_PIN_FACTORY=lgpio`를 유지해야 함.
- **Bash 3.2+ 호환**: macOS 로컬 테스트 호환성을 위해 모든 셸 스크립트에서 `declare -A`, `mapfile`/`readarray`, `${var,,}`, `|&`, GNU `find -printf` 사용 금지.
- **업로드 검증 및 보안**:
  - SoundFont는 `RIFF....sfbk` / `RIFF....DLS ` 12바이트 헤더 검증, 동반 `.cfg`는 `mt32-pi` 지원 키 및 비-바이너리/최대 64KB 검증(TiMidity++ 형식 안내 거부), ROM은 SHA-1(미일치 시 `.rom` 허용), MIDI는 `MThd` 4바이트 검증.
  - 관리자 보호 경로(`services`, SF2/ROM 업로드·삭제, 포트 변경, 전원 제어, 암호 변경)는 `PBKDF2-HMAC-SHA256`(기본 암호 `0000`, `admin_auth.json` `0600`, `HttpOnly` 쿠키, 5회 실패 시 300초 잠금)으로 서버 측에서 `401` 강제.
- **포트 변경 및 Nginx 공존**: 웹 포트 변경은 사용자 설정 파일(`~/.config/mt32-pipewire/web.env`, 유닛의 두 번째 `EnvironmentFile=-%h/...`)에 저장해 `sudo` 없이 재부팅 후 유지. `setup-nginx.sh`는 80포트 비-Nginx 서버 보호, 단독 vs 다중 서비스 공존 자동 판별, WebSocket/SSE 헤더, `nginx -t` + 무중단 `reload` 규칙을 항상 유지.
- **단독 설치 안전성**: `music-dashboard`가 없거나 `XDG_RUNTIME_DIR`가 비어 있어도 `PublishRuntimeInfo`/`ClearRuntimeInfo`/`DetectMusicDashboard`는 조용히 동작해야 함.
- **업데이트 권한 분리 및 안전성**: `postinst`가 `visudo -cf` 검증 후 `/etc/sudoers.d/mt32-pipewire-update`에 `--apply`/`--apply-bg` 고정 인자만 `NOPASSWD` 허용하고 `postrm`에서 제거. `SHA256SUMS-<arch>.txt` 검증 실패 시 `apt-get` 실행 전에 즉시 중단.

---

## 4. 개발 환경 세팅 및 빌드·배포 절차

```bash
# 셸 문법 & Python 단위 테스트 (macOS/Linux 공통)
bash -n packaging/core/srv/mt32-pipewire/bin/* install.sh uninstall.sh setup-nginx.sh
python3 -m unittest discover -s tests -v

# Go 포맷·정적 검사·단위 테스트
gofmt -w midi-dashboard
cd midi-dashboard && go vet ./... && go test -count=1 ./...

# macOS/Windows 등 비-Linux 로컬 UI 확인 (Mock 모드)
cd midi-dashboard && go run ./cmd/midi-dashboard --mock --port 8080

# Raspberry Pi (linux/arm64) 정적 크로스 컴파일
cd midi-dashboard && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w -X midi-dashboard/internal/config.AppVersion=1.2.1" -o /tmp/midi-dashboard ./cmd/midi-dashboard

# .deb 패키지 로컬 빌드 (Debian/Ubuntu)
./scripts/init-vendor.sh --prune
sudo ./build-mt32-pipewire.sh --all --version 1.2.1
```

- **자동 릴리즈**: `.github/workflows/release.yml`은 `v*.*.*` 태그 푸시(또는 `workflow_dispatch`) 시에만 `ubuntu-24.04` / `ubuntu-24.04-arm` + `debian:bookworm` 컨테이너에서 `amd64`/`arm64` `.deb`와 `SHA256SUMS-*.txt`를 GitHub Releases에 직접 업로드.

---

## 5. 주의사항 및 알려진 한계 (Gotchas)

- **PipeWire 상시 스트림과 Bitperfect 전환**: `mt32d`/`fluidsynth`는 무지연 MIDI 출력을 위해 유휴 시에도 PipeWire `running` 상태를 유지. 일반 믹싱(자동 전환 모드 포함)은 정상 동작하지만, 동거하는 `music-dashboard`에서 고해상도 Bitperfect 샘플레이트 자동 전환이 필요할 때는 `MIDI 신디사이저 구동`을 OFF로 꺼야 함.
- **I2C OLED 자동 인식 불가 & 초기화 순서**: SSD1306/SH1106은 해상도·회전 정보를 반환하지 않으므로 `hat.conf` 수동 설정 필수. 부팅 시 노이즈 방지를 위해 Page Addressing Mode(`0x20 0x02`)에서 SRAM 전체를 0으로 지운 뒤 `0xAF`를 전송하고, 종료 시 `0xAE`로 소등해야 함.
- **`aplaymidi` 직접 포트 지정 시 시각화 누락**: `aplaymidi -p 128:0`처럼 신디사이저 포트에 직결하면 `aseqdump`가 이벤트를 받지 못하므로 반드시 `14:0`(`Midi Through`)으로 보내야 OLED 레벨 바와 LCD SysEx가 동작.
- **샌드박스 Go 테스트 제약**: 로컬 포트 바인딩이 차단된 환경에서도 테스트가 통과하도록 HTTP 테스트는 `httptest.NewServer` 대신 `httptest.NewRecorder` 사용.
- **외부 라이선스 준수**: `mt32-pipewire-core` `.deb`에 포함되는 `mt32d`/`libmt32emu`는 GPL-3.0+/LGPL-2.1+이므로 공개 저장소 `vendor/munt/`의 전체 소스와 원본 라이선스 파일을 유지해야 함 (`THIRD_PARTY_LICENSES.md` 참조).
