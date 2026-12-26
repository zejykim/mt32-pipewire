# mt32-pipewire

베어메탈 [mt32-pi](https://github.com/dwhinham/mt32-pi)의 Roland MT-32(Munt) + SoundFont(FluidSynth) 신디사이저 기능을 **일반 리눅스(Debian / Ubuntu / Raspberry Pi OS Lite) + PipeWire** 위에서 데몬 서비스로 동작하도록 패키징한 프로젝트입니다.

오디오 출력을 **PipeWire**로 통합해 다른 오디오 서비스(AirPlay, DLNA, 음악 플레이어 등)와 장치 점유 충돌 없이 동시에 믹싱할 수 있으며, **공용 코어 / 라즈베리파이 HAT / 웹 대시보드**를 3개 패키지로 분리해 일반 x86_64 리눅스 PC와 라즈베리파이 + `chris-jh/mt32-pi-midi-hat` 양쪽 모두를 지원합니다.

---

## 주요 기능

- **3패키지 모듈형 구조** (`/srv/mt32-pipewire` 설치)
  - `mt32-pipewire-core` (`amd64` / `arm64` / `armhf`): Munt(`mt32d`), FluidSynth 래퍼, PipeWire 샘플레이트 자동 병합, ALSA MIDI 자동 연결(`Midi Through 14:0` 포함), 공용 제어 CLI(`midi-ctl`)
  - `mt32-pipewire-hat` (`arm64` / `armhf`): `chris-jh/mt32-pi-midi-hat` 전용 UART DIN-MIDI 브리지(`bento_ttymidi`), 부트 오버레이 설정, I2C OLED + 로터리 엔코더/버튼 제어 패널
  - `mt32-pipewire-web` (`amd64` / `arm64` / `armhf`): 단일 정적 바이너리 Go 웹 대시보드(`Midi Dashboard`, 기본 포트 `8080`)
- **PipeWire 네이티브 출력 & 공존**: 기존 PipeWire 샘플레이트 설정(`44100`/`48000`/고해상도)을 자동 병합해 다른 오디오 서버(`music-dashboard` 등)와 충돌 없이 동시 출력
- **`mt32-pi` 호환 ROM & SoundFont 자동 인식**: 파일명·확장자와 무관하게 Roland SHA-1 해시(ROM) 및 `RIFF sfbk/DLS` 헤더(SoundFont)로 자동 판별하며, 동반 `.cfg` 설정 파일과 `CM-32L` / `MT-32 Old` / `MT-32 New` ROM 세트 전환 지원
- **`Midi Dashboard` 웹 대시보드**: 엔진·ROM 세트·SoundFont 전환, 볼륨/Sink 제어, MIDI 파일 업로드·재생·정지, 관리자 암호 보호(`사운드폰트 & ROM` / `시스템 정보` / `전원 관리`), 웹 포트 변경, 같은 서버의 `Music Dashboard` 바로가기 자동 연동
- **라즈베리파이 HAT 실시간 OLED & 버튼 제어**: `SSD1306`/`SH1106`, `128×32`/`128×64`, `0°`/`180°` 회전, 실시간 채널별 MIDI 레벨 바 + Roland MT-32 20자 LCD SysEx 표시, 메뉴에서 SoundFont 및 MT-32 ROM 세트 직접 전환
- **재부팅 유지 ON/OFF & 전원 연동**: `MIDI 신디사이저 구동` OFF 시 HAT OLED 패널(소등)과 UART 브리지도 함께 중지되고, 다시 ON 하면 이전 엔진 및 켜져 있던 HAT/UART 상태가 자동 복구
- **GitHub Releases 자동 업데이트**: `midi-ctl update` CLI 및 `Midi Dashboard` 웹 원클릭 업데이트 지원(SHA-256 무결성 검증, 설정·ROM·SoundFont 보존, 활성 서비스 자동 재시작)

---

## 설치 및 실행

### 지원 환경
- Debian 12(`bookworm`) / 13(`trixie`), Ubuntu, Raspberry Pi OS Lite (`amd64`, `arm64`, `armhf`)
- PipeWire + WirePlumber 오디오 세션

### 1) 통합 설치 스크립트 (`install.sh`, 권장)

```bash
# 로컬 소스 또는 같은 폴더의 .deb 패키지로 설치
./install.sh

# GitHub Releases에서 특정 버전 다운로드 설치
./install.sh --repo zejykim/mt32-pipewire --version 1.1.0
```

| 옵션 | 설명 |
| :--- | :--- |
| `--port PORT` | `Midi Dashboard` 백엔드 포트 지정 (기본값: `8080`, 충돌 시 변경 안내) |
| `--with-hat` / `--no-hat` | `mt32-pipewire-hat` 패키지 강제 포함 / 제외 (기본: ARM 포함, x86 제외) |
| `--no-web` | `mt32-pipewire-web` (`Midi Dashboard`) 패키지 제외 |
| `--repo OWNER/REPO` | GitHub Releases에서 `.deb` 패키지 다운로드 설치 |
| `--version VER` | 설치·빌드할 패키지 버전 지정 (기본값: `1.1.0`) |
| `--skip-nginx` | Nginx 리버스 프록시(`setup-nginx.sh`) 연동 건너뛰기 |
| `-y, --yes` | 비대화형 모드로 기본값 진행 |

> 설치 중 Nginx 리버스 프록시(`setup-nginx.sh`)를 함께 선택할 수 있으며, 기존 웹 사이트(예: `music-dashboard`)가 있으면 자동으로 다중 서비스 공존 모드(호스트명 분기 또는 별도 포트)로 동작합니다. 나중에 단독으로 다시 실행할 수도 있습니다:
> ```bash
> sudo /srv/mt32-pipewire/setup-nginx.sh
> ```

### 2) GitHub Releases `.deb` 직접 설치

```bash
VER="1.1.0"
REPO="zejykim/mt32-pipewire"

# x86_64 PC (HAT 없음: core + web)
curl -LO "https://github.com/${REPO}/releases/download/v${VER}/mt32-pipewire-core_${VER}_amd64.deb"
curl -LO "https://github.com/${REPO}/releases/download/v${VER}/mt32-pipewire-web_${VER}_amd64.deb"
sudo apt update
sudo apt install --no-install-recommends "./mt32-pipewire-core_${VER}_amd64.deb" "./mt32-pipewire-web_${VER}_amd64.deb"

# 라즈베리파이 + mt32-pi-midi-hat (core + hat + web)
curl -LO "https://github.com/${REPO}/releases/download/v${VER}/mt32-pipewire-core_${VER}_arm64.deb"
curl -LO "https://github.com/${REPO}/releases/download/v${VER}/mt32-pipewire-hat_${VER}_arm64.deb"
curl -LO "https://github.com/${REPO}/releases/download/v${VER}/mt32-pipewire-web_${VER}_arm64.deb"
sudo apt update
sudo apt install --no-install-recommends \
  "./mt32-pipewire-core_${VER}_arm64.deb" \
  "./mt32-pipewire-hat_${VER}_arm64.deb" \
  "./mt32-pipewire-web_${VER}_arm64.deb"
sudo reboot
```

### 3) 제거 (`uninstall.sh`)

```bash
# 기본 제거 (ROM / SoundFont / 설정 파일 보존)
sudo /srv/mt32-pipewire/uninstall.sh

# ROM / SoundFont / 설정 파일까지 모두 삭제
sudo /srv/mt32-pipewire/uninstall.sh --purge-data

# Nginx 설정은 유지하고 제거
sudo /srv/mt32-pipewire/uninstall.sh --keep-nginx
```

---

## 사용법 및 주요 옵션

### 파일 저장 경로 (ROM / SoundFont / MIDI)

저작권 문제로 MT-32 ROM과 상용 SoundFont는 패키지에 포함되지 않습니다. 웹 대시보드에서 업로드하거나 아래 경로에 직접 복사할 수 있습니다(모두 `audio` 그룹 쓰기 권한 설정됨).

| 종류 | 경로 | 자동 인식 방식 |
| :--- | :--- | :--- |
| **MT-32 / CM-32L ROM** | `/var/lib/munt/roms/` | 파일명·확장자 무관 Roland SHA-1 해시 판별 (미일치 시 `.rom` 파일명 폴백) |
| **SoundFont (`.sf2`/`.sf3`)** | `/var/lib/fluidsynth/soundfonts/` | `RIFF sfbk` / `RIFF DLS ` 헤더 자동 판별 (기본 `FluidR3_GM.sf2`, `FluidR3_GS.sf2` 제공) |
| **SoundFont 동반 `.cfg`** | `/var/lib/fluidsynth/soundfonts/` | 동일 파일명의 `<이름>.cfg` (`mt32-pi` 형식: `gain`, `reverb*`, `chorus*`, `polyphony`) 자동 적용 |
| **MIDI 파일 (`.mid`/`.midi`)** | `/var/lib/mt32-pipewire/midi/` | `MThd` 헤더 자동 판별 (`Midi Dashboard`에서 업로드/재생/정지) |

### 웹 대시보드 (`Midi Dashboard`)

- **접속 주소**: `http://<SERVER_IP>:8080` (설치 시 변경한 포트 또는 Nginx 주소)
- **초기 관리자 암호**: `0000` (`시스템 정보` 탭의 `관리자 암호 관리` 카드에서 변경 가능)
- **탭 구성**:
  - `MIDI 제어`: 엔진 전환(`FluidSynth` / `MT-32` / `MT-32 + SF2` / `대기`), SoundFont/MT-32 ROM 빠른 선택, **MIDI 파일 플레이어**(업로드/재생/정지), 마스터 볼륨 및 출력 Sink 선택
  - `사운드폰트 & ROM` *(관리자)*: SoundFont 및 동반 `.cfg` 업로드·삭제, ROM 세트 빠른 전환 및 ROM 파일 관리
  - `시스템 정보` *(관리자)*: MIDI / HAT OLED 패널 / HAT UART ON/OFF, ALSA MIDI 포트 현황, 소프트웨어 업데이트(GitHub Releases), 웹 포트 변경(`1024~65535`), 관리자 암호 관리, 오픈소스 라이선스 고지

> **보안 안내**: `Midi Dashboard`는 신뢰된 내부 네트워크(LAN) 전용으로 설계되었습니다. 외부 인터넷에 직접 노출하지 말고, 설치 직후 초기 관리자 암호(`0000`)를 반드시 변경하세요.

### 공용 CLI (`midi-ctl`)

| 분류 | 명령어 예시 | 설명 |
| :--- | :--- | :--- |
| 상태 | `midi-ctl status [--json]` | 엔진, ROM 세트, SoundFont, 볼륨, Sink, HAT/UART 상태 조회 |
| 엔진 | `midi-ctl engine <get\|toggle\|set mt32\|fluidsynth\|both\|standby>` | 신디사이저 엔진 전환 (재부팅 후 유지) |
| 서비스 | `midi-ctl service <status [--json]\|midi\|panel\|uart> <on\|off\|toggle\|status>` | 서비스 ON/OFF (MIDI OFF 시 HAT 패널·UART 연동 중지 및 복구) |
| SoundFont | `midi-ctl sf2 <list [--json]\|get\|set FILE.sf2 [--activate]>` | SoundFont 조회 및 적용 |
| ROM 세트 | `midi-ctl rom <list [--json]\|sets [--json]\|get\|set cm32l\|mt32_old\|mt32_new\|auto [--activate]>` | ROM 파일 및 세트 조회·전환 |
| 볼륨 | `midi-ctl volume <get\|up [5%]\|down [5%]\|set 70%\|+5%\|-5%\|mute\|unmute\|toggle>` | PipeWire 기본 출력 볼륨 제어 |
| 출력 장치 | `midi-ctl sink [get\|list [--json]\|set ID]` | PipeWire 출력 Sink 조회 및 변경 |
| MIDI 포트 | `midi-ctl midi list [--json]` | ALSA 시퀀서 입·출력 포트 목록 조회 |
| 업데이트 | `midi-ctl update [check [--json]\|status [--json]\|--force]` | GitHub Releases 최신 버전 확인 및 SHA-256 검증 자동 업데이트 |

```bash
# Midi Through(14:0) 경유 재생 (활성 엔진 소리 + HAT OLED 바/LCD 동시 연동)
aplaymidi -p 14:0 /var/lib/mt32-pipewire/midi/sample.mid
```

### 라즈베리파이 HAT 부트 설정 (`config.txt` / `cmdline.txt`)

`mt32-pipewire-hat` 설치 시 `raspi-config`와 `postinst`가 아래 설정을 자동 적용합니다. 수동으로 확인하거나 직접 구성할 때는 `/boot/firmware/config.txt`(구버전 `/boot/config.txt`)와 `cmdline.txt`를 확인한 뒤 재부팅하세요.

**1) I2C 활성화**

```ini
dtparam=i2c_arm=on
```

**2) UART DIN-MIDI 오버레이 (`config.txt`)**

```ini
# Raspberry Pi 3 / 4 / Zero 2 W
enable_uart=1
dtoverlay=miniuart-bt
dtoverlay=midi-uart0

# Raspberry Pi 5
dtparam=uart0=on
dtoverlay=midi-uart0
```

**3) 시리얼 콘솔 제거 (`cmdline.txt`)**
- 기존 `cmdline.txt`의 한 줄에서 `console=serial0,115200` 항목을 제거해 UART(`/dev/ttyAMA0`)를 MIDI 전용으로 확보합니다.

> 적용 확인: 재부팅 후 `i2cdetect -y 1`에서 OLED 주소(`0x3c`)와 `ls -l /dev/ttyAMA0` 장치가 보여야 합니다.

### HAT OLED·버튼 설정 (`/etc/mt32-pipewire/hat.conf`)

I2C OLED 컨트롤러는 패널 해상도·회전 방향을 자동 인식하지 못하므로, 장착된 HAT 하드웨어에 맞게 설정한 뒤 `systemctl --user restart midi-panel.service`로 반영하세요.

| 키 | 기본값 | 설명 |
| :--- | :--- | :--- |
| `CONTROL_SCHEME` | `simple_encoder` | 조작 방식: `simple_encoder`(로터리 엔코더) 또는 `simple_buttons`(4버튼) |
| `OLED_DRIVER` | `ssd1306` | 디스플레이 드라이버: `ssd1306`(0.96") 또는 `sh1106`(1.3") |
| `OLED_HEIGHT` | `64` | OLED 세로 해상도: `32` (`128×32`) 또는 `64` (`128×64`) |
| `OLED_ROTATE` | `0` | 화면 회전: `0` 또는 `180` |
| `OLED_COL_OFFSET` | *(자동)* | 컬럼 오프셋 (미지정 시 `ssd1306=0`, `sh1106=2`) |
| `OLED_I2C_BUS` | `1` | I2C 버스 번호 |
| `OLED_I2C_ADDR` | `0x3C` | I2C OLED 주소 |
| `OLED_VISUALIZER` | `1` | 실시간 MIDI 레벨 바 & MT-32 LCD 표시 (`1`=ON, `0`=OFF) |
| `PIN_BTN_SYNTH` / `PIN_BTN_MENU` | `17` / `27` | 엔진 토글 / 메뉴 확인 버튼 GPIO (BCM) |
| `PIN_ENC_A` / `PIN_ENC_B` / `PIN_ENC_SW` | `22` / `23` / `4` | 엔코더 A·B(또는 이전/다음 버튼) / 클릭 스위치 GPIO (BCM) |

### 저사양 CPU 튜닝 (`/etc/mt32-pipewire/fluidsynth.env`)

구형 저전력 PC에서 CPU 부하를 줄이려면 `FS_EXTRA_OPTS`를 수정한 뒤 재시작하세요.

```bash
# 예: FS_EXTRA_OPTS="-o synth.polyphony=64 -o synth.reverb.active=0"
sudo nano /etc/mt32-pipewire/fluidsynth.env
systemctl --user restart mt32-fluidsynth.service
```

---

## 소스에서 빌드

```bash
./scripts/init-vendor.sh --prune
sudo ./build-mt32-pipewire.sh --all
```

개발 환경 구성, 아키텍처, 설계 원칙 및 주의사항은 [AGENTS.md](AGENTS.md)를 참고하세요.

---

## 관련 문서 및 라이선스

- [CHANGELOG.md](CHANGELOG.md) — 릴리즈 버전별 변경 이력
- [AGENTS.md](AGENTS.md) — 개발자 및 유지보수 컨텍스트
- [LICENSE](LICENSE) — 본 프로젝트 라이선스 (GNU AGPL-3.0, `AGPL-3.0-only`, Copyright (C) 2026 Kim Jinyoung)
- [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md) — 외부 라이브러리 및 서드파티 라이선스 고지
