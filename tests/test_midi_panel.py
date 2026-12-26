import importlib.util
import json
import sys
import tempfile
import types
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
PANEL_PATH = REPO_ROOT / "packaging" / "hat" / "srv" / "mt32-pipewire" / "bin" / "midi-panel.py"


class FakePixels:
    def __init__(self, width, height, fill=0):
        self.data = [[fill] * height for _ in range(width)]

    def __getitem__(self, xy):
        return self.data[xy[0]][xy[1]]


class FakeImageObj:
    def __init__(self, width, height):
        self.size = (width, height)
        self.texts = []
        self.lines = []
        self.rects = []
        self._pixels = FakePixels(width, height, fill=0)

    def convert(self, _mode):
        return self

    def load(self):
        return self._pixels


class FakeDraw:
    def __init__(self, img):
        self.img = img

    def text(self, xy, text, font=None, fill=255):
        self.img.texts.append((xy, text))
        x, y = xy
        if 0 <= x < self.img.size[0] and 0 <= y < self.img.size[1]:
            self.img._pixels.data[x][y] = 1 if fill else 0

    def line(self, coords, fill=255):
        self.img.lines.append(coords)

    def rectangle(self, coords, outline=255, fill=0):
        self.img.rects.append((coords, outline, fill))


def load_panel_module():
    fake_pil = types.ModuleType("PIL")
    fake_image = types.SimpleNamespace(new=lambda _mode, size: FakeImageObj(size[0], size[1]))
    fake_imagedraw = types.SimpleNamespace(Draw=lambda img: FakeDraw(img))
    fake_imagefont = types.SimpleNamespace(load_default=lambda: object())
    fake_pil.Image = fake_image
    fake_pil.ImageDraw = fake_imagedraw
    fake_pil.ImageFont = fake_imagefont

    sys.modules.setdefault("PIL", fake_pil)
    spec = importlib.util.spec_from_file_location("midi_panel_test", str(PANEL_PATH))
    mod = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(mod)
    return mod


panel = load_panel_module()


class FakeBus:
    def __init__(self, fail_block=False):
        self.cmds = []
        self.blocks = []
        self.fail_block = fail_block

    def write_byte_data(self, _addr, _reg, val):
        self.cmds.append(val)

    def write_i2c_block_data(self, _addr, _reg, data):
        if self.fail_block:
            raise OSError("Simulated I2C error")
        self.blocks.append(list(data))


class TestMidiPanel(unittest.TestCase):
    def test_load_config_parses_comments_and_quotes(self) -> None:
        with tempfile.NamedTemporaryFile("w", encoding="utf-8", delete=False) as tf:
            tf.write(
                "# comment\n"
                "CONTROL_SCHEME=\"simple_buttons\"\n"
                "OLED_HEIGHT = 32\n"
                "OLED_I2C_ADDR='0x3D'\n"
            )
            path = tf.name
        try:
            cfg = panel.load_config(path)
            self.assertEqual(cfg["CONTROL_SCHEME"], "simple_buttons")
            self.assertEqual(cfg["OLED_HEIGHT"], "32")
            self.assertEqual(cfg["OLED_I2C_ADDR"], "0x3D")
            self.assertEqual(cfg["PIN_BTN_SYNTH"], "17")
        finally:
            Path(path).unlink(missing_ok=True)

    def test_ssd1306_deduplicates_identical_frames_and_survives_oserror(self) -> None:
        bus = FakeBus()
        oled = panel.SSD1306(width=128, height=64, bus_factory=lambda _n: bus)
        # Must zero SRAM before turning Display ON (0xAF).
        self.assertGreater(len(bus.blocks), 0)
        self.assertEqual(bus.cmds[-1], 0xAF)
        self.assertIn(0xB0, bus.cmds)
        self.assertIn(0xB7, bus.cmds)

        img = FakeImageObj(128, 64)
        FakeDraw(img).text((0, 0), "HI", fill=255)

        init_blocks = len(bus.blocks)
        self.assertTrue(oled.display(img))
        first_count = len(bus.blocks)
        self.assertGreater(first_count, init_blocks)

        # Identical frame should not trigger extra I2C block transfers.
        self.assertFalse(oled.display(img))
        self.assertEqual(len(bus.blocks), first_count)

        # OSError should be swallowed safely.
        bus.fail_block = True
        FakeDraw(img).text((1, 0), "!", fill=255)
        self.assertFalse(oled.display(img))

        # power_off sends Display OFF (0xAE).
        bus.fail_block = False
        oled.power_off()
        self.assertEqual(bus.cmds[-1], 0xAE)

    def test_sh1106_uses_page_mode_and_col_offset(self) -> None:
        bus = FakeBus()
        oled = panel.SSD1306(width=128, height=64, driver="sh1106", bus_factory=lambda _n: bus)
        self.assertEqual(oled.col_offset, 2)
        img = FakeImageObj(128, 64)
        FakeDraw(img).text((0, 0), "OK", fill=255)
        bus.cmds.clear()
        self.assertTrue(oled.display(img))
        # SH1106 col_offset=2 -> lower col 0x02, higher col 0x10
        self.assertEqual(bus.cmds[:3], [0xB0, 0x02, 0x10])

    def test_oled_rotate_180_and_32px_menu_fits(self) -> None:
        bus = FakeBus()
        panel.SSD1306(width=128, height=32, rotate=180, bus_factory=lambda _n: bus)
        self.assertIn(0xA0, bus.cmds)
        self.assertIn(0xC0, bus.cmds)

        ctrl = panel.MidiPanelController(oled_height=32, temp_reader=lambda: "45.0C")
        ctrl.ui_state = "MENU_MAIN"
        img = ctrl.render_frame(width=128, height=32)
        item_ys = [xy[1] for xy, _ in img.texts[1:]]
        self.assertEqual(len(item_ys), 2)
        self.assertLessEqual(item_ys[1], 21)

    def test_controller_menu_flow_caching_and_error_notice(self) -> None:
        calls = []
        fail_toggle = {"flag": False}
        now = {"t": 100.0}

        def fake_ctl(*args):
            calls.append(args)
            if args == ("status", "--json"):
                return 0, json.dumps(
                    {
                        "engine": "fluidsynth",
                        "soundfont": "FluidR3_GM.sf2",
                        "volume": 65,
                        "muted": False,
                        "sink": "USB DAC",
                        "ip": "192.168.1.99",
                        "roms_ready": False,
                    }
                )
            if args == ("sf2", "list"):
                return 0, "FluidR3_GM.sf2\nGeneralUser_GS.sf2"
            if args == ("engine", "toggle"):
                if fail_toggle["flag"]:
                    return 1, ""
                return 0, ""
            return 0, ""

        ctrl = panel.MidiPanelController(
            oled_height=32,
            run_ctl=fake_ctl,
            status_poll_interval=2.0,
            menu_timeout=10.0,
            clock=lambda: now["t"],
            temp_reader=lambda: "48.2C",
        )
        ctrl.start_worker()
        try:
            # First poll hits midi-ctl; immediate second poll uses cache.
            ctrl.maybe_refresh_status()
            ctrl.maybe_refresh_status()
            self.assertEqual(calls.count(("status", "--json")), 1)

            # After poll interval passes, refreshes again.
            now["t"] += 2.5
            ctrl.maybe_refresh_status()
            self.assertEqual(calls.count(("status", "--json")), 2)

            # Enter main menu -> select SoundFont -> choose second SF2.
            ctrl.on_confirm()
            self.assertEqual(ctrl.ui_state, "MENU_MAIN")
            ctrl.on_next()
            ctrl.on_confirm()
            self.assertEqual(ctrl.ui_state, "MENU_SF2")
            ctrl._cmd_queue.join()
            self.assertEqual(ctrl.sf2_cache, ["FluidR3_GM.sf2", "GeneralUser_GS.sf2"])

            ctrl.on_next()
            ctrl.on_confirm()
            self.assertEqual(ctrl.ui_state, "STATUS")
            ctrl._cmd_queue.join()
            self.assertIn(("sf2", "set", "GeneralUser_GS.sf2", "--activate"), calls)

            # MENU_VOL on 32px OLED should still render volume level.
            ctrl.ui_state = "MENU_VOL"
            ctrl.notice_text = None
            img = ctrl.render_frame(width=128, height=32)
            rendered_text = " ".join(t for _, t in img.texts)
            self.assertIn("65%", rendered_text)

            # Failed toggle shows error notice.
            fail_toggle["flag"] = True
            ctrl.on_toggle_synth()
            ctrl._cmd_queue.join()
            self.assertEqual(ctrl.notice_text, "Switch Failed!\nCheck ROMs")

            # Idle timeout returns to STATUS.
            ctrl.ui_state = "MENU_INFO"
            now["t"] += 15.0
            ctrl.tick_timeouts()
            self.assertEqual(ctrl.ui_state, "STATUS")
        finally:
            ctrl.stop_worker()

    def test_controller_rom_menu_and_status_label(self) -> None:
        calls = []

        def fake_ctl(*args):
            calls.append(args)
            if args == ("status", "--json"):
                return 0, json.dumps(
                    {
                        "engine": "mt32",
                        "soundfont": "FluidR3_GM.sf2",
                        "volume": 80,
                        "muted": False,
                        "sink": "Built-in Audio",
                        "ip": "192.168.1.99",
                        "roms_ready": True,
                        "rom_set": "cm32l",
                        "rom_set_label": "CM-32L v1.02",
                    }
                )
            if args == ("rom", "sets", "--json"):
                return 0, json.dumps(
                    [
                        {"id": "cm32l", "label": "CM-32L v1.02", "short": "CM-32L 1.02", "active": True},
                        {"id": "mt32_old", "label": "MT-32 Old v1.07", "short": "MT-32 1.07", "active": False},
                        {"id": "mt32_new", "label": "MT-32 New v2.07", "short": "MT-32 2.07", "active": False},
                    ]
                )
            return 0, ""

        ctrl = panel.MidiPanelController(oled_height=32, run_ctl=fake_ctl, temp_reader=lambda: "45.0C")
        ctrl.start_worker()
        try:
            ctrl.refresh_status()
            status_img = ctrl.render_frame(width=128, height=32)
            status_text = " ".join(t for _, t in status_img.texts)
            self.assertIn("CM-32L v1.02", status_text)

            # Enter main menu -> Select MT-32 ROM (index 2)
            ctrl.on_confirm()
            ctrl.on_next()
            ctrl.on_next()
            ctrl.on_confirm()
            self.assertEqual(ctrl.ui_state, "MENU_ROM")
            ctrl._cmd_queue.join()

            rom_img = ctrl.render_frame(width=128, height=32)
            self.assertEqual(rom_img.texts[0][1], "= MT-32 ROMS =")
            item_ys = [xy[1] for xy, _ in rom_img.texts[1:]]
            self.assertEqual(len(item_ys), 2)
            self.assertLessEqual(item_ys[1], 21)

            # Select mt32_new (2 steps down from index 0)
            ctrl.on_next()
            ctrl.on_next()
            ctrl.on_confirm()
            ctrl._cmd_queue.join()
            self.assertIn(("rom", "set", "mt32_new", "--activate"), calls)
        finally:
            ctrl.stop_worker()

    def test_midi_visualizer_parsing_decay_and_oled_bars(self) -> None:
        now = {"t": 50.0}
        vis = panel.MidiVisualizer(clock=lambda: now["t"])
        ctrl = panel.MidiPanelController(
            oled_height=32,
            visualizer=vis,
            clock=lambda: now["t"],
            temp_reader=lambda: "44.0C",
        )
        ctrl.status_cache = {
            "engine": "mt32",
            "soundfont": "FluidR3_GM.sf2",
            "volume": 80,
            "muted": False,
            "sink": "PipeWire",
            "ip": "192.168.1.99",
            "roms_ready": True,
            "rom_set": "cm32l",
            "rom_set_label": "CM-32L v1.02",
        }

        # Initially idle -> static status text, no bar rects.
        idle_img = ctrl.render_frame(width=128, height=32)
        self.assertEqual(len(idle_img.rects), 0)
        self.assertFalse(ctrl.is_animating())

        # Feed real aseqdump events (MT-32 LCD SysEx + Note On on Ch 1 and Ch 9).
        self.assertTrue(
            vis.feed_aseqdump_line(
                " 14:0   System exclusive           F0 41 10 16 12 20 00 00 "
                "4D 54 33 32 2D 50 49 50 45 57 49 52 45 20 54 45 53 54 20 20 28 F7"
            )
        )
        self.assertTrue(vis.feed_aseqdump_line(" 14:0   Note on                 1, note 60, velocity 105"))
        self.assertTrue(vis.feed_aseqdump_line(" 14:0   Note on                 9, note 36, velocity 110"))
        self.assertTrue(ctrl.is_animating())

        active, bars_mt32, peaks_mt32, lcd = vis.snapshot("mt32")
        self.assertTrue(active)
        self.assertEqual(len(bars_mt32), 8)
        self.assertEqual(lcd, "MT32-PIPEWIRE TEST")
        self.assertGreater(bars_mt32[0], 0.8)  # Ch 1
        self.assertGreater(bars_mt32[7], 0.8)  # Ch 9 (Rhythm)
        self.assertGreater(peaks_mt32[0], 0.8)

        # FluidSynth mode exposes all 16 channels.
        _, bars_gm, _, _ = vis.snapshot("fluidsynth")
        self.assertEqual(len(bars_gm), 16)

        # 128x32 OLED shows LCD text in header and draws bars inside bounds.
        img32 = ctrl.render_frame(width=128, height=32)
        self.assertEqual(img32.texts[0][1], "MT32-PIPEWIRE TEST")
        self.assertGreater(len(img32.rects), 0)
        for (x0, y0, x1, y1), _, _ in img32.rects:
            self.assertGreaterEqual(x0, 0)
            self.assertLess(x1, 128)
            self.assertGreaterEqual(y0, 12)
            self.assertLess(y1, 32)

        # 128x64 OLED also renders LCD text and bars inside bounds.
        img64 = ctrl.render_frame(width=128, height=64)
        texts64 = " ".join(t for _, t in img64.texts)
        self.assertIn("MT32-PIPEWIRE TEST", texts64)
        self.assertGreater(len(img64.rects), 0)
        for (x0, y0, x1, y1), _, _ in img64.rects:
            self.assertGreaterEqual(y0, 26)
            self.assertLess(y1, 64)

        # Note off + time advance -> bars decay cleanly to 0 and revert to static STATUS.
        vis.feed_aseqdump_line(" 14:0   Note off                1, note 60, velocity 0")
        vis.feed_aseqdump_line(" 14:0   Note off                9, note 36, velocity 0")
        for _ in range(10):
            now["t"] += 0.5
            vis.tick()
        active_after, bars_after, peaks_after, lcd_after = vis.snapshot("mt32")
        self.assertFalse(active_after)
        self.assertEqual(max(bars_after), 0.0)
        self.assertEqual(max(peaks_after), 0.0)
        self.assertEqual(lcd_after, "")
        self.assertFalse(ctrl.is_animating())

        # Verify dirty-page diff in SSD1306 sends fewer I2C blocks when only 1 page changes.
        bus = FakeBus()
        oled = panel.SSD1306(width=128, height=64, bus_factory=lambda _n: bus)
        img_a = FakeImageObj(128, 64)
        FakeDraw(img_a).text((0, 0), "TOP", fill=255)
        oled.display(img_a)
        bus.blocks.clear()
        img_b = FakeImageObj(128, 64)
        FakeDraw(img_b).text((0, 0), "TOP", fill=255)
        FakeDraw(img_b).text((0, 56), "BOT", fill=255)
        self.assertTrue(oled.display(img_b))
        # Only 1 page out of 8 changed -> 128/16 = 8 blocks (instead of 64 blocks).
        self.assertEqual(len(bus.blocks), 8)


if __name__ == "__main__":
    unittest.main()
