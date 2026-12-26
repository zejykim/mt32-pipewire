# Third-Party Licenses & Notices

`mt32-pipewire` 자체 스크립트, 패키징 코드, `midi-ctl`, `midi-panel.py`, `midi-dashboard` 소스는 `Copyright (C) 2026 Kim Jinyoung`이며 [GNU AGPL-3.0](LICENSE) (`AGPL-3.0-only`)을 따릅니다.
`vendor/`에 포함되거나 런타임·프론트엔드에서 사용되는 외부 구성 요소는 각 원본 라이선스를 유지합니다.

---

## 1. Vendored Components (`vendor/`)

| 구성 요소 | 버전 / 범위 | SPDX 라이선스 | 출처 URL | 용도 |
| :--- | :--- | :--- | :--- | :--- |
| **Munt (`mt32emu`)** | `vendor/munt` 스냅샷 (런타임) | `LGPL-2.1-or-later` | https://github.com/munt/munt | Roland MT-32 / CM-32L 에뮬레이션 코어 라이브러리 (`libmt32emu`) |
| **Munt (`mt32emu_alsadrv`)** | `vendor/munt` 스냅샷 (런타임) | `GPL-3.0-or-later` | https://github.com/munt/munt | 헤드리스 ALSA 시퀀서 데몬 (`mt32d`) |
| **bento_ttymidi** | `vendor/bento_ttymidi` 스냅샷 (런타임, HAT) | `MIT` | https://github.com/terioto/bento_ttymidi | 라즈베리파이 UART DIN-MIDI ↔ ALSA 시퀀서 브리지 |

> **GPL / LGPL 소스 공개 고지:**
> `mt32-pipewire-core` `.deb` 패키지에는 `LGPL-2.1-or-later` / `GPL-3.0-or-later` 라이선스의 `libmt32emu` 및 `mt32d` 바이너리가 포함됩니다. 빌드 시 사용된 전체 소스와 원본 라이선스 파일(`COPYING*`, `LICENSE*`)을 저장소 `vendor/munt/`에 함께 유지합니다.

---

## 2. Runtime System Dependencies (APT)

Debian / Raspberry Pi OS 공식 저장소에서 런타임에 설치되는 주요 패키지입니다.

| 패키지 / 구성 요소 | SPDX 라이선스 | 출처 URL | 비고 |
| :--- | :--- | :--- | :--- |
| **FluidSynth** | `LGPL-2.1-or-later` | https://www.fluidsynth.org/ | SoundFont 신디사이저 (`core`) |
| **PipeWire / WirePlumber** | `MIT` | https://pipewire.org/ | 저지연 오디오 서버 및 세션 매니저 (`core`) |
| **ALSA Utils** (`aconnect`, `aplaymidi`, `aseqdump`) | `GPL-2.0-or-later` | https://www.alsa-project.org/ | ALSA 시퀀서 유틸리티 (`core`) |
| **FluidR3 GM / GS SoundFonts** | `MIT` | https://packages.debian.org/fluid-soundfont-gm | 기본 General MIDI/GS 사운드폰트 (`core`) |
| **Pillow (`python3-pil`)** | `MIT-CMU` | https://python-pillow.org/ | OLED 프레임버퍼 렌더링 (`hat`) |
| **gpiozero (`python3-gpiozero`)** | `BSD-3-Clause` | https://gpiozero.readthedocs.io/ | GPIO 버튼·로터리 엔코더 제어 (`hat`) |
| **smbus2 (`python3-smbus2`)** | `MIT` | https://github.com/kplindegaard/smbus2 | I2C 통신 (`hat`) |
| **lgpio (`python3-lgpio`)** | `Unlicense` | https://abyz.me.uk/lg/py_lgpio.html | Raspberry Pi GPIO 백엔드 (`hat`) |

---

## 3. Go Backend (`midi-dashboard/`)

- `midi-dashboard/go.mod`에는 외부 서드파티 Go 모듈 의존성이 없습니다.
- **Go Standard Library** (`go 1.24`, 런타임 정적 링크): `BSD-3-Clause` — https://go.dev/

---

## 4. Frontend Libraries (CDN)

| 라이브러리 | 버전 | SPDX 라이선스 | 출처 URL |
| :--- | :--- | :--- | :--- |
| **Vue.js** | `3.5.13` | `MIT` | https://vuejs.org/ |
| **Tailwind CSS** | Play CDN | `MIT` | https://tailwindcss.com/ |
| **Lucide Icons** | `0.469.0` | `ISC` | https://lucide.dev/ |

---

## 5. Trademark & Copyright Disclaimer

- **Roland**, **MT-32**, **CM-32L**, **LAPC-I**는 Roland Corporation의 등록 상표이며, 본 프로젝트는 Roland Corporation과 어떠한 제휴나 승인 관계도 없습니다.
- 본 저장소 및 릴리즈 패키지에는 **저작권이 있는 MT-32 / CM-32L ROM 파일이나 상용 SoundFont(`.sf2`)가 포함되어 있지 않습니다.** 사용자가 적법하게 보유한 파일을 직접 배치해야 합니다.
