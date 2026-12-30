# Changelog

이 프로젝트의 주요 변경 사항은 이 파일에 기록됩니다.
형식은 [Keep a Changelog 1.1.0](https://keepachangelog.com/ko/1.1.0/)과 [Semantic Versioning](https://semver.org/lang/ko/)을 따릅니다.

## [1.2.1] - 2026-12-30

### Fixed
- **브라우저 탭 파비콘 테마 색상 자동 연동**: 브라우저 탭 파비콘이 현재 적용된 테마(다크/라이트)의 강조색과 자동으로 일치하도록 개선하고, 테마 전환 및 업데이트 시 브라우저 캐시로 인해 이전 파비콘이 남는 문제를 수정했습니다.

## [1.2.0] - 2026-12-29

### Changed
- **`Midi Dashboard` UI 디자인 개편**: 동반 서비스인 `Music Dashboard`와 시각적 일관성을 맞추기 위해 웜 크림(라이트)·웜 에스프레소(다크) 테마와 플랫 레드 포인트 디자인, 풀폭 상단 헤더, 무그림자 플랫 컨트롤, 3px 볼륨 슬라이더, 헤어라인 구분선, 시맨틱 상태 배지 및 파비콘을 적용했습니다.

### Fixed
- **Windows 로컬 Mock 모드 호환성 보완**: 비-Linux(Windows) 환경에서도 `Midi Dashboard`를 `--mock` 모드로 빌드 및 실행할 수 있도록 수정했습니다.

## [1.1.0] - 2026-12-26

### Added
- **GitHub Releases 기반 자동 업데이트 (CLI & 웹 대시보드)**: `midi-ctl update` 명령과 `Midi Dashboard`의 `시스템 정보` 탭(관리자 전용)에서 최신 릴리즈 확인, SHA-256 무결성 검증, 설치된 패키지(`core`/`hat`/`web`) 자동 업그레이드 및 활성 서비스 재시작을 지원합니다.

### Changed
- **프로젝트 라이선스 변경 (`GNU AGPL-3.0`)**: 본 프로젝트 자체 코드의 라이선스를 `MIT`에서 `GNU AGPL-3.0`(`AGPL-3.0-only`, Copyright (C) 2026 Kim Jinyoung)으로 변경했습니다.
- **HAT I2C 라이브러리 교체**: 라즈베리파이 HAT OLED 제어 패널의 I2C 의존성을 `python3-smbus`에서 `MIT` 라이선스의 `python3-smbus2`로 변경했습니다.

## [1.0.0] - 2026-12-25

### Added
- **3패키지 모듈형 배포 및 통합 설치·제거 스크립트**: `mt32-pipewire-core`, `mt32-pipewire-hat`, `mt32-pipewire-web` 패키지를 `/srv/mt32-pipewire` 경로 기준으로 분리하고, `install.sh` / `uninstall.sh` / `setup-nginx.sh`를 통해 설치·제거 및 다중 서비스 공존 환경의 Nginx 리버스 프록시 연동을 지원합니다.
- **PipeWire 네이티브 출력 및 샘플레이트 자동 병합**: 기존 PipeWire 클럭 설정을 유지하면서 `44100`/`48000` Hz를 자동 병합해 다른 오디오 서비스와 충돌 없이 동시 믹싱할 수 있습니다.
- **`mt32-pi` 호환 ROM·SoundFont 자동 인식 및 `.cfg` 지원**: 파일명·확장자와 무관하게 Roland MT-32/CM-32L ROM(SHA-1 해시)과 SoundFont(`RIFF sfbk/DLS`)를 자동 판별하고, 동반 `.cfg`(`gain`, `reverb*`, `chorus*`, `polyphony`) 설정 파일 업로드 및 자동 적용을 지원합니다.
- **MT-32 / CM-32L ROM 세트 빠른 전환**: `CM-32L`, `MT-32 Old(1.0x)`, `MT-32 New(2.0x)` ROM 세트를 CLI(`midi-ctl rom sets/get/set`), HAT OLED 메뉴(`Select MT-32 ROM`), 웹 대시보드에서 선택·전환하고 재부팅 후에도 유지할 수 있습니다.
- **`Midi Dashboard` 웹 대시보드**: 엔진·ROM 세트·SoundFont 전환, 볼륨 및 출력 Sink 제어, MIDI 파일 업로드/재생/정지(`Midi Through 14:0` 경유), 관리자 암호 관리(기본 `0000`, `사운드폰트 & ROM` / `시스템 정보` / `전원 관리` 보호), 웹 포트 변경(`1024~65535`), 전원 관리(재부팅/종료), 오픈소스 라이선스 고지 화면을 제공합니다.
- **동일 서버 `Music Dashboard` 자동 바로가기 연동**: `music-dashboard`가 실행 중일 때 헤더에 아이콘 전용 바로가기가 자동 표시되며, 런타임 상태 파일(`$XDG_RUNTIME_DIR/mt32-pipewire/web.json`)을 기록·정리해 `music-dashboard`에서도 `Midi Dashboard` 켜짐/꺼짐 상태를 즉시 감지할 수 있습니다.
- **라즈베리파이 HAT OLED 실시간 시각화 및 전원 연동**: `SSD1306`/`SH1106` (`128×32`/`128×64`, `0°`/`180°` 회전)에서 실시간 MIDI 채널별 레벨 바 및 Roland MT-32 20자 LCD SysEx를 표시하며, `MIDI 신디사이저 구동` OFF/ON 시 HAT 패널(OLED 소등)과 UART 브리지가 함께 중지·복구됩니다.
- **공용 CLI (`midi-ctl`) 확장**: `--json` 출력을 포함한 `engine`, `service`, `sf2`, `rom`, `volume`, `sink`, `midi`, `status` 서브커맨드와 `Midi Through(14:0)` 상시 자동 라우팅을 지원합니다.
