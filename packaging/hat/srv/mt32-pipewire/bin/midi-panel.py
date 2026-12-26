#!/usr/bin/env python3
"""mt32-pipewire HAT OLED & GPIO control panel daemon.

Zero PyPI dependencies: uses python3-smbus2, python3-pil, and python3-gpiozero.
All I2C writes happen strictly on the main thread; slow midi-ctl calls execute
serially on a single background worker thread.
"""

import json
import os
import queue
import re
import shutil
import signal
import subprocess
import sys
import threading
import time

try:
    import smbus2
except ImportError:
    smbus2 = None

try:
    from PIL import Image, ImageDraw, ImageFont
except ImportError:
    Image = None
    ImageDraw = None
    ImageFont = None

try:
    from gpiozero import Button, RotaryEncoder
except ImportError:
    Button = None
    RotaryEncoder = None

CONF_PATH = "/etc/mt32-pipewire/hat.conf"
MIDI_CTL_BIN = "/srv/mt32-pipewire/bin/midi-ctl"

DEFAULT_CONFIG = {
    "CONTROL_SCHEME": "simple_encoder",
    "OLED_DRIVER": "ssd1306",
    "OLED_COL_OFFSET": "",
    "OLED_ROTATE": "0",
    "OLED_HEIGHT": "64",
    "OLED_I2C_BUS": "1",
    "OLED_I2C_ADDR": "0x3C",
    "OLED_VISUALIZER": "1",
    "PIN_BTN_SYNTH": "17",
    "PIN_BTN_MENU": "27",
    "PIN_ENC_A": "22",
    "PIN_ENC_B": "23",
    "PIN_ENC_SW": "4",
}

DEFAULT_STATUS = {
    "engine": "standby",
    "soundfont": "Default",
    "volume": 0,
    "muted": False,
    "sink": "PipeWire",
    "ip": "Offline",
    "roms_ready": False,
    "rom_set": "",
    "rom_set_label": "",
}

ENGINE_LABELS = {
    "mt32": "MT-32",
    "fluidsynth": "SoundFont",
    "both": "MT32+SF2",
    "standby": "STANDBY",
}

MENU_ITEMS = [
    "Toggle MT32/SF2",
    "Select SoundFont",
    "Select MT-32 ROM",
    "PW Volume",
    "System Info",
    "<- Back",
]

STATUS_POLL_INTERVAL = 2.0
MENU_TIMEOUT_SECONDS = 10.0
NOTICE_DURATION = 0.8
ERROR_LOG_INTERVAL = 10.0

MT32_BAR_CHANNELS = (1, 2, 3, 4, 5, 6, 7, 9)
BAR_DECAY_PER_SEC = 1.8
PEAK_HOLD_SECONDS = 0.35
PEAK_FALL_PER_SEC = 1.1
ACTIVE_HOLD_SECONDS = 3.0
LCD_HOLD_SECONDS = 4.0
HELD_NOTE_FLOOR = 0.22

_RE_NOTE_ON = re.compile(r"Note on\s+(\d+),\s*note\s+(\d+),\s*velocity\s+(\d+)")
_RE_NOTE_OFF = re.compile(r"Note off\s+(\d+),\s*note\s+(\d+)")
_RE_CC = re.compile(r"Control change\s+(\d+),\s*controller\s+(\d+),\s*value\s+(\d+)")
_RE_SYSEX = re.compile(r"System exclusive\s+([0-9A-Fa-f ]+)")
_RE_CLIENT_LINE = re.compile(r"^client\s+(\d+):")
_RE_PORT_LINE = re.compile(r"^\s+(\d+)\s+")
_RE_PID_TAG = re.compile(r"\bpid=(\d+)\b")
_EXCLUDED_INPUT_CLIENTS = ("MT-32", "FLUID Synth", "Midi Through", "PipeWire", "aseqdump")


def load_config(path=CONF_PATH):
    """Load key=value HAT configuration file with defaults."""
    cfg = dict(DEFAULT_CONFIG)
    if path and os.path.isfile(path):
        with open(path, "r", encoding="utf-8") as f:
            for raw in f:
                line = raw.strip()
                if not line or line.startswith("#") or "=" not in line:
                    continue
                k, v = line.split("=", 1)
                key = k.strip()
                if key:
                    cfg[key] = v.strip().strip('"').strip("'")
    return cfg


def default_run_ctl(*args):
    """Execute midi-ctl returning (returncode, stdout)."""
    try:
        proc = subprocess.run(
            [MIDI_CTL_BIN, *args],
            text=True,
            capture_output=True,
            check=False,
        )
        return proc.returncode, proc.stdout.strip()
    except OSError as exc:
        print(f"[midi-panel] midi-ctl exec error: {exc}", file=sys.stderr)
        return 1, ""


class SSD1306:
    """Lightweight python3-smbus2 + PIL I2C OLED driver (SSD1306 & SH1106, no PyPI packages)."""

    def __init__(
        self,
        bus_num=1,
        addr=0x3C,
        width=128,
        height=64,
        driver="ssd1306",
        col_offset=None,
        rotate=0,
        bus_factory=None,
    ):
        factory = bus_factory if bus_factory is not None else smbus2.SMBus
        self.bus = factory(bus_num)
        self.addr = addr
        self.width = width
        self.height = height
        self.pages = height // 8
        self.driver = str(driver or "ssd1306").strip().lower()
        self.rotate = 180 if int(rotate or 0) == 180 else 0
        if col_offset is not None and str(col_offset).strip() != "":
            self.col_offset = int(col_offset)
        else:
            self.col_offset = 2 if self.driver == "sh1106" else 0
        self._last_buf = None
        self._last_err_time = 0.0
        com_pins = 0x12 if height == 64 else 0x02
        seg_remap = 0xA0 if self.rotate == 180 else 0xA1
        com_scan = 0xC0 if self.rotate == 180 else 0xC8

        # Keep display OFF (0xAE) until SRAM is fully zeroed to prevent power-on snow flash.
        self._cmd(
            0xAE, 0xD5, 0x80, 0xA8, height - 1, 0xD3, 0x00, 0x40,
            0x8D, 0x14, 0x20, 0x02, seg_remap, com_scan, 0xDA, com_pins,
            0x81, 0xCF, 0xD9, 0xF1, 0xDB, 0x40, 0xA4, 0xA6,
        )
        # Clear full panel RAM (132 cols for SH1106 to clear edge columns too).
        clear_cols = 132 if self.driver == "sh1106" else self.width
        clear_offset = 0 if self.driver == "sh1106" else self.col_offset
        self._write_pages(bytes(clear_cols * self.pages), col_width=clear_cols, col_offset=clear_offset)
        self._last_buf = bytes(self.width * self.pages)
        self._cmd(0xAF)

    def _cmd(self, *cmds):
        for c in cmds:
            self.bus.write_byte_data(self.addr, 0x00, c)

    def _write_pages(self, buf, col_width=None, col_offset=None, prev_buf=None):
        w = self.width if col_width is None else col_width
        off = self.col_offset if col_offset is None else col_offset
        col_low = off & 0x0F
        col_high = 0x10 | ((off >> 4) & 0x0F)
        use_diff = prev_buf is not None and len(prev_buf) == len(buf)
        for page in range(self.pages):
            start = page * w
            end = start + w
            row = buf[start:end]
            if use_diff and row == prev_buf[start:end]:
                continue
            self._cmd(0xB0 | page, col_low, col_high)
            for i in range(0, len(row), 16):
                self.bus.write_i2c_block_data(self.addr, 0x40, list(row[i:i + 16]))

    def _write_buffer(self, buf, prev_buf=None):
        self._write_pages(buf, prev_buf=prev_buf)

    def display(self, image):
        img = image.convert("1")
        px = img.load()
        buf = bytearray(self.width * self.pages)
        idx = 0
        for page in range(self.pages):
            y0 = page * 8
            for x in range(self.width):
                byte = 0
                for bit in range(8):
                    if px[x, y0 + bit]:
                        byte |= (1 << bit)
                buf[idx] = byte
                idx += 1

        raw_buf = bytes(buf)
        if raw_buf == self._last_buf:
            return False

        try:
            self._write_buffer(raw_buf, prev_buf=self._last_buf)
            self._last_buf = raw_buf
            return True
        except OSError as exc:
            now = time.monotonic()
            if now - self._last_err_time >= ERROR_LOG_INTERVAL:
                print(f"[midi-panel] I2C write error: {exc}", file=sys.stderr)
                self._last_err_time = now
            return False

    def clear(self):
        empty = bytes(self.width * self.pages)
        try:
            self._write_buffer(empty)
            self._last_buf = empty
        except OSError:
            pass

    def power_off(self):
        self.clear()
        try:
            self._cmd(0xAE)
        except OSError:
            pass


class MidiVisualizer:
    """Thread-safe MIDI activity bar meter and Roland MT-32 LCD SysEx parser."""

    def __init__(self, clock=time.monotonic):
        self.clock = clock
        self._lock = threading.Lock()
        self.levels = [0.0] * 16
        self.peaks = [0.0] * 16
        self.peak_hold_until = [0.0] * 16
        self.active_notes = [set() for _ in range(16)]
        self.last_activity = -1e9
        self.last_tick = self.clock()
        self.lcd_text = ""
        self.lcd_until = 0.0

    def feed_aseqdump_line(self, line):
        """Parse one line from aseqdump output; return True if visual state updated."""
        now = self.clock()
        m = _RE_NOTE_ON.search(line)
        if m:
            ch = int(m.group(1))
            note = int(m.group(2))
            vel = int(m.group(3))
            if not (0 <= ch < 16):
                return False
            with self._lock:
                if vel > 0:
                    self.active_notes[ch].add(note)
                    lvl = min(1.0, 0.25 + 0.75 * (vel / 127.0))
                    if lvl > self.levels[ch]:
                        self.levels[ch] = lvl
                    if lvl >= self.peaks[ch]:
                        self.peaks[ch] = lvl
                        self.peak_hold_until[ch] = now + PEAK_HOLD_SECONDS
                    self.last_activity = now
                    return True
                self.active_notes[ch].discard(note)
                return False

        m = _RE_NOTE_OFF.search(line)
        if m:
            ch = int(m.group(1))
            note = int(m.group(2))
            if 0 <= ch < 16:
                with self._lock:
                    self.active_notes[ch].discard(note)
            return False

        m = _RE_CC.search(line)
        if m:
            ch = int(m.group(1))
            ctrl = int(m.group(2))
            if 0 <= ch < 16 and ctrl in (120, 123):
                with self._lock:
                    self.active_notes[ch].clear()
            return False

        m = _RE_SYSEX.search(line)
        if m:
            tokens = m.group(1).split()
            try:
                data = bytes(int(tok, 16) for tok in tokens)
            except ValueError:
                return False
            # Roland MT-32 LCD SysEx: F0 41 <dev> 16 12 20 00 <offset> <ascii...> <chk> F7
            if (
                len(data) >= 10
                and data[0] == 0xF0
                and data[1] == 0x41
                and data[3] == 0x16
                and data[4] == 0x12
                and data[5] == 0x20
                and data[6] == 0x00
            ):
                offset = data[7]
                if offset < 20:
                    payload = data[8:-2]
                    with self._lock:
                        buf = list((self.lcd_text if now < self.lcd_until else "").ljust(20)[:20])
                        for i, b in enumerate(payload):
                            pos = offset + i
                            if pos >= 20:
                                break
                            buf[pos] = chr(b) if 0x20 <= b <= 0x7E else " "
                        self.lcd_text = "".join(buf).rstrip()
                        self.lcd_until = now + LCD_HOLD_SECONDS
                        self.last_activity = now
                        return True
        return False

    def _tick_locked(self, now):
        dt = max(0.0, min(0.5, now - self.last_tick))
        self.last_tick = now
        if dt <= 0.0:
            return
        for ch in range(16):
            floor = HELD_NOTE_FLOOR if self.active_notes[ch] else 0.0
            if self.levels[ch] > floor:
                self.levels[ch] = max(floor, self.levels[ch] - BAR_DECAY_PER_SEC * dt)
            if now >= self.peak_hold_until[ch] and self.peaks[ch] > self.levels[ch]:
                self.peaks[ch] = max(self.levels[ch], self.peaks[ch] - PEAK_FALL_PER_SEC * dt)

    def tick(self):
        now = self.clock()
        with self._lock:
            self._tick_locked(now)

    def is_animating(self):
        now = self.clock()
        with self._lock:
            if (now - self.last_activity) < ACTIVE_HOLD_SECONDS:
                return True
            if self.lcd_text and now < self.lcd_until:
                return True
            return any(v > 0.01 for v in self.levels) or any(v > 0.01 for v in self.peaks)

    def snapshot(self, mode):
        now = self.clock()
        with self._lock:
            self._tick_locked(now)
            active_lcd = self.lcd_text if (self.lcd_text and now < self.lcd_until) else ""
            is_active = (
                (now - self.last_activity) < ACTIVE_HOLD_SECONDS
                or bool(active_lcd)
                or any(v > 0.01 for v in self.levels)
                or any(v > 0.01 for v in self.peaks)
            )
            if mode == "mt32":
                bars = []
                peaks = []
                for idx, ch in enumerate(MT32_BAR_CHANNELS):
                    if idx == 0:
                        bars.append(max(self.levels[0], self.levels[ch]))
                        peaks.append(max(self.peaks[0], self.peaks[ch]))
                    else:
                        bars.append(self.levels[ch])
                        peaks.append(self.peaks[ch])
            else:
                bars = list(self.levels)
                peaks = list(self.peaks)
            return is_active, bars, peaks, active_lcd


class MidiActivityMonitor:
    """Monitors ALSA MIDI input ports via aseqdump and feeds MidiVisualizer."""

    def __init__(self, visualizer, on_activity=None):
        self.visualizer = visualizer
        self.on_activity = on_activity
        self._stop_event = threading.Event()
        self._proc = None
        self._reader_thread = None
        self._sync_thread = None
        self._aseq_client = None

    def start(self):
        aseq_bin = shutil.which("aseqdump")
        if not aseq_bin:
            return
        stdbuf_bin = shutil.which("stdbuf")
        cmd = [stdbuf_bin, "-oL", aseq_bin, "-p", "14:0"] if stdbuf_bin else [aseq_bin, "-p", "14:0"]
        try:
            self._proc = subprocess.Popen(
                cmd,
                stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL,
                text=True,
                bufsize=1,
            )
        except OSError as exc:
            print(f"[midi-panel] aseqdump start warning: {exc}", file=sys.stderr)
            return

        self._stop_event.clear()
        self._reader_thread = threading.Thread(target=self._read_loop, daemon=True)
        self._sync_thread = threading.Thread(target=self._sync_loop, daemon=True)
        self._reader_thread.start()
        self._sync_thread.start()

    def stop(self, timeout=1.5):
        self._stop_event.set()
        proc = self._proc
        if proc is not None:
            try:
                proc.terminate()
                proc.wait(timeout=timeout)
            except Exception:
                try:
                    proc.kill()
                except Exception:
                    pass
            self._proc = None
        if self._reader_thread is not None:
            self._reader_thread.join(timeout=timeout)
            self._reader_thread = None
        if self._sync_thread is not None:
            self._sync_thread.join(timeout=timeout)
            self._sync_thread = None

    def _read_loop(self):
        proc = self._proc
        if proc is None or proc.stdout is None:
            return
        try:
            for line in proc.stdout:
                if self._stop_event.is_set():
                    break
                if self.visualizer.feed_aseqdump_line(line) and self.on_activity is not None:
                    self.on_activity()
        except Exception:
            pass

    def _find_aseq_client(self, pid):
        try:
            out = subprocess.check_output(
                ["aconnect", "-o", "-l"],
                text=True,
                stderr=subprocess.DEVNULL,
            )
        except Exception:
            return None
        for line in out.splitlines():
            m = _RE_CLIENT_LINE.match(line)
            if m and "aseqdump" in line:
                pm = _RE_PID_TAG.search(line)
                if pm and int(pm.group(1)) == pid:
                    return m.group(1)
        return None

    def _sync_connections(self):
        proc = self._proc
        if proc is None or proc.poll() is not None:
            return
        if self._aseq_client is None:
            self._aseq_client = self._find_aseq_client(proc.pid)
        if not self._aseq_client:
            return
        try:
            inp = subprocess.check_output(
                ["aconnect", "-i", "-l"],
                text=True,
                stderr=subprocess.DEVNULL,
            )
        except Exception:
            return
        cur_client = None
        excluded = False
        for line in inp.splitlines():
            mc = _RE_CLIENT_LINE.match(line)
            if mc:
                cur_client = int(mc.group(1))
                excluded = any(tag in line for tag in _EXCLUDED_INPUT_CLIENTS)
                continue
            if cur_client is None or cur_client < 16 or excluded:
                continue
            mp = _RE_PORT_LINE.match(line)
            if mp:
                src = f"{cur_client}:{mp.group(1)}"
                dst = f"{self._aseq_client}:0"
                subprocess.run(
                    ["aconnect", src, dst],
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                    check=False,
                )

    def _sync_loop(self):
        while not self._stop_event.is_set():
            self._sync_connections()
            self._stop_event.wait(timeout=3.0)


def _draw_bars(draw, width, top_y, bot_y, bars, peaks):
    count = len(bars)
    if count <= 0:
        return
    if count <= 8:
        slot = max(4, width // count)
        bar_w = max(2, slot - 4)
        x0 = (slot - bar_w) // 2
    else:
        slot = max(2, width // count)
        bar_w = max(2, slot - 2)
        x0 = (slot - bar_w) // 2
    max_h = max(1, bot_y - top_y + 1)

    for i, lvl in enumerate(bars):
        lvl_clamped = max(0.0, min(1.0, float(lvl)))
        pk_clamped = max(0.0, min(1.0, float(peaks[i])))
        x_left = i * slot + x0
        x_right = x_left + bar_w - 1
        bar_h = int(round(lvl_clamped * max_h))
        if bar_h > 0:
            y = bot_y
            limit_y = max(top_y, bot_y - bar_h + 1)
            while y >= limit_y:
                seg_top = max(top_y, y - 1)
                draw.rectangle((x_left, seg_top, x_right, y), outline=255, fill=255)
                y -= 3
        if pk_clamped > 0.02:
            peak_h = int(round(pk_clamped * max_h))
            peak_y = max(top_y, bot_y - peak_h + 1)
            draw.line((x_left, peak_y, x_right, peak_y), fill=255)


class MidiPanelController:
    """Thread-safe UI state machine, command queue, and frame renderer."""

    def __init__(
        self,
        oled_height=64,
        run_ctl=default_run_ctl,
        status_poll_interval=STATUS_POLL_INTERVAL,
        menu_timeout=MENU_TIMEOUT_SECONDS,
        notice_duration=NOTICE_DURATION,
        clock=time.monotonic,
        temp_reader=None,
        visualizer=None,
    ):
        self.oled_height = oled_height
        self.run_ctl = run_ctl
        self.status_poll_interval = status_poll_interval
        self.menu_timeout = menu_timeout
        self.notice_duration = notice_duration
        self.clock = clock
        self.temp_reader = temp_reader if temp_reader is not None else self._read_cpu_temp
        self.visualizer = visualizer if visualizer is not None else MidiVisualizer(clock=self.clock)

        self._lock = threading.Lock()
        self.redraw_event = threading.Event()
        self._cmd_queue = queue.Queue()
        self._stop_event = threading.Event()
        self._worker = None

        self.ui_state = "STATUS"
        self.menu_index = 0
        self.last_interaction = self.clock()
        self.status_cache = dict(DEFAULT_STATUS)
        self.sf2_cache = []
        self.rom_sets_cache = []
        self.last_status_poll = None
        self.status_dirty = True
        self.notice_text = None
        self.notice_until = 0.0
        self._font = ImageFont.load_default() if ImageFont is not None else None

    @staticmethod
    def _read_cpu_temp():
        try:
            with open("/sys/class/thermal/thermal_zone0/temp", "r", encoding="utf-8") as f:
                return f"{float(f.read().strip()) / 1000:.1f}C"
        except Exception:
            return "N/A"

    def start_worker(self):
        if self._worker is not None and self._worker.is_alive():
            return
        self._stop_event.clear()
        self._worker = threading.Thread(target=self._worker_loop, daemon=True)
        self._worker.start()

    def stop_worker(self, timeout=2.0):
        self._stop_event.set()
        self._cmd_queue.put(None)
        if self._worker is not None:
            self._worker.join(timeout=timeout)
            self._worker = None

    def _enqueue(self, action, *args, fail_notice=None, refresh_status=True):
        self._cmd_queue.put((action, args, fail_notice, refresh_status))

    def _worker_loop(self):
        while not self._stop_event.is_set():
            try:
                item = self._cmd_queue.get(timeout=0.5)
            except queue.Empty:
                continue
            if item is None:
                self._cmd_queue.task_done()
                break
            action, args, fail_notice, refresh_status = item
            try:
                if action == "ctl":
                    rc, _ = self.run_ctl(*args)
                    if rc != 0 and fail_notice:
                        self.set_notice(fail_notice)
                elif action == "load_sf2":
                    self.refresh_sf2_list()
                elif action == "load_roms":
                    self.refresh_rom_sets()
            finally:
                if refresh_status:
                    with self._lock:
                        self.status_dirty = True
                self.redraw_event.set()
                self._cmd_queue.task_done()

    def set_notice(self, msg, duration=None):
        dur = self.notice_duration if duration is None else duration
        with self._lock:
            self.notice_text = msg
            self.notice_until = self.clock() + dur
        self.redraw_event.set()

    def refresh_status(self):
        rc, raw = self.run_ctl("status", "--json")
        if rc == 0 and raw:
            try:
                parsed = json.loads(raw)
                if isinstance(parsed, dict):
                    merged = dict(DEFAULT_STATUS)
                    merged.update(parsed)
                    with self._lock:
                        self.status_cache = merged
                        self.last_status_poll = self.clock()
                        self.status_dirty = False
                    return
            except (ValueError, TypeError):
                pass
        with self._lock:
            self.last_status_poll = self.clock()
            self.status_dirty = False

    def refresh_sf2_list(self):
        rc, raw = self.run_ctl("sf2", "list")
        if rc == 0:
            items = [line.strip() for line in raw.splitlines() if line.strip()]
            with self._lock:
                self.sf2_cache = items

    def refresh_rom_sets(self):
        rc, raw = self.run_ctl("rom", "sets", "--json")
        if rc == 0 and raw:
            try:
                parsed = json.loads(raw)
                if isinstance(parsed, list):
                    with self._lock:
                        self.rom_sets_cache = parsed
                        if self.ui_state == "MENU_ROM":
                            active_idx = 0
                            for i, item in enumerate(parsed):
                                if item.get("active"):
                                    active_idx = i
                                    break
                            self.menu_index = active_idx
            except (ValueError, TypeError):
                pass

    def maybe_refresh_status(self):
        now = self.clock()
        with self._lock:
            should_poll = (
                self.status_dirty
                or self.last_status_poll is None
                or (now - self.last_status_poll >= self.status_poll_interval)
            )
        if should_poll:
            self.refresh_status()

    def tick_timeouts(self):
        now = self.clock()
        with self._lock:
            if self.notice_text is not None and now >= self.notice_until:
                self.notice_text = None
            if self.ui_state != "STATUS" and (now - self.last_interaction > self.menu_timeout):
                self.ui_state = "STATUS"

    def on_next(self):
        with self._lock:
            self.last_interaction = self.clock()
            state = self.ui_state
            if state not in ("STATUS", "MENU_VOL"):
                self.menu_index += 1
        if state in ("STATUS", "MENU_VOL"):
            self._enqueue("ctl", "volume", "up", "5%")
        self.redraw_event.set()

    def on_prev(self):
        with self._lock:
            self.last_interaction = self.clock()
            state = self.ui_state
            if state not in ("STATUS", "MENU_VOL"):
                self.menu_index -= 1
        if state in ("STATUS", "MENU_VOL"):
            self._enqueue("ctl", "volume", "down", "5%")
        self.redraw_event.set()

    def on_toggle_synth(self):
        with self._lock:
            self.last_interaction = self.clock()
            self.notice_text = "Switching Engine..."
            self.notice_until = self.clock() + self.notice_duration
        self._enqueue(
            "ctl",
            "engine",
            "toggle",
            fail_notice="Switch Failed!\nCheck ROMs",
        )
        self.redraw_event.set()

    def on_confirm(self):
        cmd = None
        with self._lock:
            self.last_interaction = self.clock()
            if self.ui_state == "STATUS":
                self.ui_state = "MENU_MAIN"
                self.menu_index = 0
            elif self.ui_state == "MENU_MAIN":
                sel = self.menu_index % len(MENU_ITEMS)
                if sel == 0:
                    self.notice_text = "Switching Engine..."
                    self.notice_until = self.clock() + self.notice_duration
                    self.ui_state = "STATUS"
                    cmd = ("ctl", ("engine", "toggle"), "Switch Failed!\nCheck ROMs", True)
                elif sel == 1:
                    self.ui_state = "MENU_SF2"
                    self.menu_index = 0
                    cmd = ("load_sf2", (), None, False)
                elif sel == 2:
                    self.ui_state = "MENU_ROM"
                    self.menu_index = 0
                    cmd = ("load_roms", (), None, False)
                elif sel == 3:
                    self.ui_state = "MENU_VOL"
                elif sel == 4:
                    self.ui_state = "MENU_INFO"
                else:
                    self.ui_state = "STATUS"
            elif self.ui_state == "MENU_SF2":
                if self.sf2_cache:
                    chosen = self.sf2_cache[self.menu_index % len(self.sf2_cache)]
                    self.notice_text = f"Loading SF2:\n{chosen[:18]}"
                    self.notice_until = self.clock() + self.notice_duration
                    cmd = ("ctl", ("sf2", "set", chosen, "--activate"), "SF2 Load Failed!", True)
                self.ui_state = "STATUS"
            elif self.ui_state == "MENU_ROM":
                if self.rom_sets_cache:
                    chosen = self.rom_sets_cache[self.menu_index % len(self.rom_sets_cache)]
                    short_lbl = chosen.get("short") or chosen.get("label") or chosen.get("id")
                    self.notice_text = f"Loading ROM:\n{short_lbl[:18]}"
                    self.notice_until = self.clock() + self.notice_duration
                    cmd = ("ctl", ("rom", "set", chosen["id"], "--activate"), "ROM Load Failed!", True)
                self.ui_state = "STATUS"
            else:
                self.ui_state = "STATUS"

        if cmd is not None:
            action, args, fail_notice, refresh_status = cmd
            self._enqueue(action, *args, fail_notice=fail_notice, refresh_status=refresh_status)
        self.redraw_event.set()

    def is_animating(self):
        with self._lock:
            if self.ui_state != "STATUS" or self.notice_text is not None:
                return False
            if self.status_cache.get("engine") == "standby":
                return False
        return self.visualizer.is_animating()

    def _snapshot(self):
        with self._lock:
            return {
                "ui_state": self.ui_state,
                "menu_index": self.menu_index,
                "status": dict(self.status_cache),
                "sf2s": list(self.sf2_cache),
                "rom_sets": list(self.rom_sets_cache),
                "notice_text": self.notice_text,
            }

    def render_frame(self, width=128, height=None):
        """Render current UI state to a 1-bit PIL image."""
        if height is None:
            height = self.oled_height
        img = Image.new("1", (width, height))
        draw = ImageDraw.Draw(img)
        snap = self._snapshot()
        font = self._font

        if snap["notice_text"]:
            y = 6 if height <= 32 else 20
            for line in snap["notice_text"].split("\n"):
                draw.text((6, y), line, font=font, fill=255)
                y += 12
            return img

        state = snap["ui_state"]
        st = snap["status"]

        if state == "STATUS":
            label = ENGINE_LABELS.get(st["engine"], st["engine"])
            vol_str = "MUTE" if st["muted"] else f"V:{st['volume']}%"
            sf_short = os.path.splitext(str(st["soundfont"]))[0]
            rom_lbl = str(st.get("rom_set_label") or "").strip() or "Roland MT-32/CM"
            line1 = rom_lbl[:20] if st["engine"] == "mt32" else sf_short[:20]

            vis_active, bars, peaks, lcd_text = self.visualizer.snapshot(st["engine"])
            if vis_active and st["engine"] != "standby":
                if height <= 32:
                    if lcd_text:
                        draw.text((0, 0), lcd_text[:20], font=font, fill=255)
                    else:
                        draw.text((0, 0), f"[{label}]", font=font, fill=255)
                        draw.text((86, 0), vol_str, font=font, fill=255)
                    draw.line((0, 10, width, 10), fill=255)
                    _draw_bars(draw, width, 12, height - 1, bars, peaks)
                else:
                    draw.text((0, 0), f"[{label}]", font=font, fill=255)
                    draw.text((86, 0), vol_str, font=font, fill=255)
                    draw.line((0, 11, width, 11), fill=255)
                    draw.text((0, 13), (lcd_text or line1)[:20], font=font, fill=255)
                    _draw_bars(draw, width, 26, height - 2, bars, peaks)
            else:
                draw.text((0, 0), f"[{label}]", font=font, fill=255)
                draw.text((86, 0), vol_str, font=font, fill=255)
                draw.line((0, 11, width, 11), fill=255)
                draw.text((0, 16), line1, font=font, fill=255)
                if height >= 64:
                    draw.text((0, 28), "Out: PipeWire", font=font, fill=255)
                    draw.line((0, 48, width, 48), fill=255)
                    draw.text((0, 52), "Btn:Menu  Turn:Vol", font=font, fill=255)

        elif state == "MENU_MAIN":
            idx = snap["menu_index"] % len(MENU_ITEMS)
            draw.text((0, 0), "= MAIN MENU =", font=font, fill=255)
            div_y = 10 if height <= 32 else 11
            draw.line((0, div_y, width, div_y), fill=255)
            visible = 2 if height <= 32 else 4
            start = max(0, min(idx - 1, len(MENU_ITEMS) - visible))
            y = 11 if height <= 32 else 14
            step = 10 if height <= 32 else 12
            for i in range(start, min(start + visible, len(MENU_ITEMS))):
                draw.text((0, y), f"{'> ' if i == idx else '  '}{MENU_ITEMS[i]}", font=font, fill=255)
                y += step

        elif state == "MENU_SF2":
            sf2s = snap["sf2s"]
            draw.text((0, 0), "= SOUNDFONTS =", font=font, fill=255)
            div_y = 10 if height <= 32 else 11
            draw.line((0, div_y, width, div_y), fill=255)
            if not sf2s:
                draw.text((0, 16), "No .sf2 files", font=font, fill=255)
            else:
                idx = snap["menu_index"] % len(sf2s)
                visible = 2 if height <= 32 else 4
                start = max(0, min(idx - 1, len(sf2s) - visible))
                y = 11 if height <= 32 else 14
                step = 10 if height <= 32 else 12
                for i in range(start, min(start + visible, len(sf2s))):
                    draw.text((0, y), f"{'> ' if i == idx else '  '}{sf2s[i][:18]}", font=font, fill=255)
                    y += step

        elif state == "MENU_ROM":
            rom_sets = snap["rom_sets"]
            draw.text((0, 0), "= MT-32 ROMS =", font=font, fill=255)
            div_y = 10 if height <= 32 else 11
            draw.line((0, div_y, width, div_y), fill=255)
            if not rom_sets:
                draw.text((0, 16), "No ROM sets", font=font, fill=255)
            else:
                idx = snap["menu_index"] % len(rom_sets)
                visible = 2 if height <= 32 else 4
                start = max(0, min(idx - 1, len(rom_sets) - visible))
                y = 11 if height <= 32 else 14
                step = 10 if height <= 32 else 12
                for i in range(start, min(start + visible, len(rom_sets))):
                    item = rom_sets[i]
                    lbl = item.get("short") or item.get("label") or item.get("id") or ""
                    mark = "*" if item.get("active") else ""
                    draw.text((0, y), f"{'> ' if i == idx else '  '}{mark}{lbl[:17]}", font=font, fill=255)
                    y += step

        elif state == "MENU_VOL":
            draw.text((0, 0), "= PW VOLUME =", font=font, fill=255)
            draw.line((0, 11, width, 11), fill=255)
            lvl = "MUTED" if st["muted"] else f"{st['volume']}%"
            if height <= 32:
                draw.text((0, 16), f"Level: {lvl}", font=font, fill=255)
            else:
                draw.text((0, 18), f"Sink: {str(st['sink'])[:14]}", font=font, fill=255)
                draw.text((0, 32), f"Level: {lvl}", font=font, fill=255)
                bar_w = int(120 * max(0, min(int(st["volume"]), 100)) / 100)
                draw.rectangle((4, 46, 124, 56), outline=255, fill=0)
                draw.rectangle((4, 46, 4 + bar_w, 56), outline=255, fill=255)

        elif state == "MENU_INFO":
            draw.text((0, 0), "= SYSTEM INFO =", font=font, fill=255)
            draw.line((0, 11, width, 11), fill=255)
            draw.text((0, 15), f"IP: {st['ip']}", font=font, fill=255)
            if height >= 64:
                temp = self.temp_reader()
                draw.text((0, 28), f"Temp: {temp}", font=font, fill=255)
                draw.text((0, 41), f"Sink: {str(st['sink'])[:14]}", font=font, fill=255)

        return img


def main():
    # Ensure lgpio has a writable working directory for its notify pipe (.lgd-nfy*).
    try:
        cwd = os.getcwd()
        if not os.access(cwd, os.W_OK):
            fallback_dir = os.environ.get("XDG_RUNTIME_DIR") or "/tmp"
            if os.path.isdir(fallback_dir) and os.access(fallback_dir, os.W_OK):
                os.chdir(fallback_dir)
    except OSError:
        pass

    cfg = load_config()
    control_scheme = cfg["CONTROL_SCHEME"]
    oled_driver = cfg["OLED_DRIVER"]
    oled_col_offset = cfg["OLED_COL_OFFSET"]
    oled_rotate = int(cfg["OLED_ROTATE"])
    oled_height = int(cfg["OLED_HEIGHT"])
    oled_bus = int(cfg["OLED_I2C_BUS"])
    oled_addr = int(cfg["OLED_I2C_ADDR"], 0)
    oled_visualizer = str(cfg.get("OLED_VISUALIZER", "1")).strip().lower() not in ("0", "false", "no")
    pin_btn_synth = int(cfg["PIN_BTN_SYNTH"])
    pin_btn_menu = int(cfg["PIN_BTN_MENU"])
    pin_enc_a = int(cfg["PIN_ENC_A"])
    pin_enc_b = int(cfg["PIN_ENC_B"])
    pin_enc_sw = int(cfg["PIN_ENC_SW"])

    controller = MidiPanelController(oled_height=oled_height)
    monitor = None
    stop_requested = threading.Event()
    device = None
    gpio_devices = []

    def _handle_signal(_signum, _frame):
        stop_requested.set()
        controller.redraw_event.set()

    signal.signal(signal.SIGTERM, _handle_signal)
    signal.signal(signal.SIGINT, _handle_signal)

    try:
        if smbus2 is not None:
            try:
                device = SSD1306(
                    bus_num=oled_bus,
                    addr=oled_addr,
                    width=128,
                    height=oled_height,
                    driver=oled_driver,
                    col_offset=oled_col_offset if oled_col_offset != "" else None,
                    rotate=oled_rotate,
                )
            except Exception as exc:
                print(f"[midi-panel] OLED Init Warning: {exc}", file=sys.stderr)

        controller.start_worker()
        if oled_visualizer:
            monitor = MidiActivityMonitor(controller.visualizer, on_activity=controller.redraw_event.set)
            monitor.start()

        # Keep references to GPIO objects so they are not garbage-collected.
        if Button is not None:
            try:
                btn_synth = Button(pin_btn_synth, bounce_time=0.15)
                btn_menu = Button(pin_btn_menu, bounce_time=0.15)
                btn_synth.when_pressed = controller.on_toggle_synth
                btn_menu.when_pressed = controller.on_confirm
                gpio_devices.extend([btn_synth, btn_menu])

                if control_scheme == "simple_encoder" and RotaryEncoder is not None:
                    rotor = RotaryEncoder(pin_enc_a, pin_enc_b, wrap=True)
                    btn_enc = Button(pin_enc_sw, bounce_time=0.15)
                    rotor.when_rotated_clockwise = controller.on_next
                    rotor.when_rotated_counter_clockwise = controller.on_prev
                    btn_enc.when_pressed = controller.on_confirm
                    gpio_devices.extend([rotor, btn_enc])
                else:
                    btn_prev = Button(pin_enc_a, bounce_time=0.15)
                    btn_next = Button(pin_enc_b, bounce_time=0.15)
                    btn_prev.when_pressed = controller.on_prev
                    btn_next.when_pressed = controller.on_next
                    gpio_devices.extend([btn_prev, btn_next])
            except Exception as exc:
                print(f"[midi-panel] GPIO Init Warning: {exc}", file=sys.stderr)

        while not stop_requested.is_set():
            controller.tick_timeouts()
            if device is not None and Image is not None:
                controller.maybe_refresh_status()
                img = controller.render_frame(width=device.width, height=device.height)
                device.display(img)
            wait_s = 0.065 if controller.is_animating() else 0.25
            controller.redraw_event.wait(timeout=wait_s)
            controller.redraw_event.clear()
    finally:
        if monitor is not None:
            monitor.stop()
        controller.stop_worker()
        for dev in gpio_devices:
            try:
                dev.close()
            except Exception:
                pass
        if device is not None:
            device.power_off()


if __name__ == "__main__":
    main()
