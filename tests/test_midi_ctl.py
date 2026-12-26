import json
import os
import stat
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
MIDI_CTL = REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "midi-ctl"


def make_exec(path: Path, content: str) -> None:
    path.write_text(textwrap.dedent(content).lstrip(), encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)


class TestMidiCtl(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.bin_dir = self.root / "bin"
        self.bin_dir.mkdir()
        self.sf2_dir = self.root / "soundfonts"
        self.sf2_dir.mkdir()
        self.rom_dir = self.root / "roms"
        self.rom_dir.mkdir()
        self.sf2_link = self.root / "current.sf2"
        self.state_dir = self.root / "state"
        self.state_dir.mkdir()
        self.systemd_dir = self.root / "systemd-user"
        self.systemd_dir.mkdir()
        self.state_file = self.state_dir / "state.env"
        self.uart_dev = self.root / "ttyAMA0"
        self.log_file = self.state_dir / "calls.log"
        self.log_file.write_text("", encoding="utf-8")

        for u in [
            "mt32-fluidsynth.service",
            "munt.service",
            "midi-auto-connect.service",
            "midi-panel.service",
            "uart-midi.service",
        ]:
            (self.systemd_dir / u).write_text("[Unit]\n", encoding="utf-8")

        (self.sf2_dir / "FluidR3_GM.sf2").write_text("gm", encoding="utf-8")
        (self.sf2_dir / "GeneralUser_GS.sf2").write_text("gs", encoding="utf-8")
        self.sf2_link.symlink_to(self.sf2_dir / "FluidR3_GM.sf2")

        # Fake systemctl supporting active/enabled/masked/cat
        make_exec(
            self.bin_dir / "systemctl",
            """
            #!/usr/bin/env bash
            echo "systemctl $*" >> "$FAKE_LOG"
            STATE_DIR="$FAKE_STATE"
            UNIT_DIR="$FAKE_SYSTEMD_DIR"
            if [ "${1:-}" = "--user" ]; then shift; fi
            cmd="${1:-}"; shift || true
            case "$cmd" in
              cat)
                [ -f "$UNIT_DIR/${1:-}" ]
                ;;
              is-active)
                [ "${1:-}" = "--quiet" ] && shift
                unit="${1:-}"
                [ -f "$STATE_DIR/${unit}.active" ]
                ;;
              is-enabled)
                unit="${1:-}"
                if [ -f "$STATE_DIR/${unit}.masked" ]; then
                  echo "masked"
                  exit 1
                elif [ -f "$STATE_DIR/${unit}.enabled" ]; then
                  echo "enabled"
                  exit 0
                else
                  echo "disabled"
                  exit 1
                fi
                ;;
              enable)
                now=0
                if [ "${1:-}" = "--now" ]; then now=1; shift; fi
                for u in "$@"; do
                  touch "$STATE_DIR/${u}.enabled"
                  if [ "$now" -eq 1 ]; then touch "$STATE_DIR/${u}.active"; fi
                done
                ;;
              disable)
                now=0
                if [ "${1:-}" = "--now" ]; then now=1; shift; fi
                for u in "$@"; do
                  rm -f "$STATE_DIR/${u}.enabled"
                  if [ "$now" -eq 1 ]; then rm -f "$STATE_DIR/${u}.active"; fi
                done
                ;;
              mask)
                for u in "$@"; do
                  touch "$STATE_DIR/${u}.masked"
                  rm -f "$STATE_DIR/${u}.enabled" "$STATE_DIR/${u}.active"
                done
                ;;
              unmask)
                for u in "$@"; do
                  rm -f "$STATE_DIR/${u}.masked"
                done
                ;;
              start|restart)
                for u in "$@"; do
                  touch "$STATE_DIR/${u}.active"
                done
                ;;
              stop)
                for u in "$@"; do
                  rm -f "$STATE_DIR/${u}.active"
                done
                ;;
            esac
            """,
        )

        # Fake wpctl
        make_exec(
            self.bin_dir / "wpctl",
            """
            #!/usr/bin/env bash
            echo "wpctl $*" >> "$FAKE_LOG"
            case "${1:-}" in
              get-volume)
                echo "${FAKE_WPCTL_VOL:-Volume: 0.75}"
                ;;
              inspect)
                cat <<EOF
            id 42, type PipeWire:Interface:Node
              node.description = "${FAKE_SINK_DESC:-Built-in Audio Analog Stereo}"
            EOF
                ;;
              status)
                cat <<'EOF'
            PipeWire 'pipewire-0'
            Audio
             ├─ Devices:
             │      40. Built-in Audio
             ├─ Sinks:
             │  *   42. Built-in Audio Analog Stereo       [vol: 0.75]
             │      55. USB DAC "Hi-Fi" Output             [vol: 1.00 MUTED]
             ├─ Sources:
             │      43. Built-in Audio Analog Stereo       [vol: 1.00]
            Video
             ├─ Sinks:
             │      99. Virtual Video Sink
            EOF
                ;;
              set-volume|set-mute|set-default)
                exit 0
                ;;
            esac
            """,
        )

        # Fake aconnect
        make_exec(
            self.bin_dir / "aconnect",
            """
            #!/usr/bin/env bash
            if [ "${1:-}" = "-i" ]; then
              cat <<'EOF'
            client 0: 'System' [type=kernel]
                0 'Timer           '
            client 20: 'USB MIDI Adapter' [type=kernel,card=1]
                0 'USB MIDI Adapter MIDI 1'
            EOF
            elif [ "${1:-}" = "-o" ]; then
              cat <<'EOF'
            client 14: 'Midi Through' [type=kernel]
                0 'Midi Through Port-0'
            client 128: 'FLUID Synth (1234)' [type=user,pid=1234]
                0 'Synth input port (1234:0)'
            EOF
            fi
            """,
        )

        # Fake ip
        make_exec(
            self.bin_dir / "ip",
            """
            #!/usr/bin/env bash
            echo "1.1.1.1 via 192.168.1.1 dev eth0 src 192.168.1.50 uid 1000"
            """,
        )

        self.env = dict(os.environ)
        self.env.update(
            {
                "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
                "MT32_SF2_DIR": str(self.sf2_dir),
                "MT32_SF2_LINK": str(self.sf2_link),
                "MT32_ROM_DIR": str(self.rom_dir),
                "MT32_STATE_FILE": str(self.state_file),
                "MT32_SYSTEMD_USER_DIR": str(self.systemd_dir),
                "MT32_UART_DEVICE": str(self.uart_dev),
                "FAKE_STATE": str(self.state_dir),
                "FAKE_SYSTEMD_DIR": str(self.systemd_dir),
                "FAKE_LOG": str(self.log_file),
            }
        )

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def run_ctl(self, *args: str, env_extra=None) -> subprocess.CompletedProcess:
        env = dict(self.env)
        if env_extra:
            env.update(env_extra)
        return subprocess.run(
            ["bash", str(MIDI_CTL), *args],
            env=env,
            text=True,
            capture_output=True,
            check=False,
        )

    def test_status_json_fields_and_escaping(self) -> None:
        (self.state_dir / "mt32-fluidsynth.service.active").touch()
        (self.state_dir / "mt32-fluidsynth.service.enabled").touch()
        (self.state_dir / "midi-auto-connect.service.active").touch()
        (self.state_dir / "midi-panel.service.enabled").touch()
        (self.state_dir / "midi-panel.service.active").touch()
        self.uart_dev.write_text("", encoding="utf-8")

        res = self.run_ctl(
            "status",
            "--json",
            env_extra={
                "FAKE_WPCTL_VOL": "Volume: 0.42 [MUTED]",
                "FAKE_SINK_DESC": 'USB "DAC"\\Pro',
            },
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        data = json.loads(res.stdout)
        self.assertEqual(data["engine"], "fluidsynth")
        self.assertEqual(data["soundfont"], "FluidR3_GM.sf2")
        self.assertEqual(data["volume"], 42)
        self.assertIs(data["muted"], True)
        self.assertEqual(data["sink"], 'USB "DAC"\\Pro')
        self.assertEqual(data["ip"], "192.168.1.50")
        self.assertIs(data["roms_ready"], False)
        self.assertIs(data["midi_enabled"], True)
        self.assertEqual(data["last_engine"], "fluidsynth")
        self.assertIs(data["auto_connect"], True)
        self.assertIs(data["panel_installed"], True)
        self.assertIs(data["panel_enabled"], True)
        self.assertIs(data["panel_active"], True)
        self.assertIs(data["uart_installed"], True)
        self.assertIs(data["uart_enabled"], False)
        self.assertIs(data["uart_active"], False)
        self.assertIs(data["uart_device_present"], True)

    def test_persistent_service_midi_off_and_on_restores_engine(self) -> None:
        (self.rom_dir / "MT32_CONTROL.ROM").write_text("rom", encoding="utf-8")
        self.assertEqual(self.run_ctl("engine", "set", "mt32").returncode, 0)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "mt32")
        self.assertIn("LAST_ENGINE=mt32", self.state_file.read_text(encoding="utf-8"))
        self.assertTrue((self.state_dir / "mt32-fluidsynth.service.masked").exists())
        self.assertTrue((self.state_dir / "munt.service.enabled").exists())
        self.assertTrue((self.state_dir / "midi-auto-connect.service.enabled").exists())

        # Turn MIDI completely OFF persistently
        self.assertEqual(self.run_ctl("service", "midi", "off").returncode, 0)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "standby")
        self.assertEqual(self.run_ctl("service", "midi", "status").stdout.strip(), "off")
        self.assertTrue((self.state_dir / "munt.service.masked").exists())
        self.assertTrue((self.state_dir / "midi-auto-connect.service.masked").exists())
        # LAST_ENGINE must be preserved across off
        self.assertIn("LAST_ENGINE=mt32", self.state_file.read_text(encoding="utf-8"))

        # Turn MIDI back ON -> restores mt32
        self.assertEqual(self.run_ctl("service", "midi", "on").returncode, 0)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "mt32")

        # Turn OFF, remove ROM, turn ON -> safely falls back to fluidsynth
        self.assertEqual(self.run_ctl("service", "midi", "off").returncode, 0)
        (self.rom_dir / "MT32_CONTROL.ROM").unlink()
        self.assertEqual(self.run_ctl("service", "midi", "on").returncode, 0)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "fluidsynth")

    def test_persistent_panel_and_uart_are_independent(self) -> None:
        self.assertEqual(self.run_ctl("service", "panel", "on").returncode, 0)
        self.assertEqual(self.run_ctl("service", "uart", "off").returncode, 0)

        st = json.loads(self.run_ctl("service", "status", "--json").stdout)
        self.assertIs(st["panel"]["enabled"], True)
        self.assertIs(st["panel"]["active"], True)
        self.assertIs(st["uart"]["enabled"], False)
        self.assertIs(st["uart"]["active"], False)

        # Turn UART on, panel off
        self.assertEqual(self.run_ctl("service", "uart", "on").returncode, 0)
        self.assertEqual(self.run_ctl("service", "panel", "off").returncode, 0)

        st2 = json.loads(self.run_ctl("service", "status", "--json").stdout)
        self.assertIs(st2["panel"]["enabled"], False)
        self.assertIs(st2["panel"]["active"], False)
        self.assertIs(st2["uart"]["enabled"], True)
        self.assertIs(st2["uart"]["active"], True)

        # Missing unit returns error on mutation, not-installed on status
        (self.systemd_dir / "uart-midi.service").unlink()
        self.assertEqual(self.run_ctl("service", "uart", "status").stdout.strip(), "not-installed")
        self.assertNotEqual(self.run_ctl("service", "uart", "on").returncode, 0)

    def test_midi_off_cascades_hat_and_uart_and_restores_on(self) -> None:
        (self.rom_dir / "MT32_CONTROL.ROM").write_text("rom", encoding="utf-8")
        self.assertEqual(self.run_ctl("engine", "set", "mt32").returncode, 0)
        self.assertEqual(self.run_ctl("service", "panel", "on").returncode, 0)
        self.assertEqual(self.run_ctl("service", "uart", "on").returncode, 0)

        # Turn MIDI OFF -> panel & uart stop/mask, prior states saved
        self.assertEqual(self.run_ctl("service", "midi", "off").returncode, 0)
        st_off = json.loads(self.run_ctl("service", "status", "--json").stdout)
        self.assertIs(st_off["midi"]["enabled"], False)
        self.assertIs(st_off["panel"]["enabled"], False)
        self.assertIs(st_off["panel"]["active"], False)
        self.assertIs(st_off["uart"]["enabled"], False)
        self.assertIs(st_off["uart"]["active"], False)
        state_txt = self.state_file.read_text(encoding="utf-8")
        self.assertIn("LAST_PANEL=true", state_txt)
        self.assertIn("LAST_UART=true", state_txt)

        # Idempotent second OFF preserves saved HAT states
        self.assertEqual(self.run_ctl("service", "midi", "off").returncode, 0)
        state_txt2 = self.state_file.read_text(encoding="utf-8")
        self.assertIn("LAST_PANEL=true", state_txt2)
        self.assertIn("LAST_UART=true", state_txt2)

        # Turn MIDI ON -> mt32 + panel + uart all restored
        self.assertEqual(self.run_ctl("service", "midi", "on").returncode, 0)
        st_on = json.loads(self.run_ctl("service", "status", "--json").stdout)
        self.assertEqual(st_on["midi"]["engine"], "mt32")
        self.assertIs(st_on["panel"]["enabled"], True)
        self.assertIs(st_on["panel"]["active"], True)
        self.assertIs(st_on["uart"]["enabled"], True)
        self.assertIs(st_on["uart"]["active"], True)

        # Turn panel OFF manually while uart stays ON -> OFF -> ON restores only uart
        self.assertEqual(self.run_ctl("service", "panel", "off").returncode, 0)
        self.assertEqual(self.run_ctl("service", "midi", "off").returncode, 0)
        self.assertEqual(self.run_ctl("service", "midi", "on").returncode, 0)
        st_on2 = json.loads(self.run_ctl("service", "status", "--json").stdout)
        self.assertIs(st_on2["panel"]["enabled"], False)
        self.assertIs(st_on2["panel"]["active"], False)
        self.assertIs(st_on2["uart"]["enabled"], True)
        self.assertIs(st_on2["uart"]["active"], True)

    def test_engine_mt32_blocked_without_roms_and_keeps_fluidsynth(self) -> None:
        (self.state_dir / "mt32-fluidsynth.service.active").touch()
        res = self.run_ctl("engine", "set", "mt32")
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("ROM", res.stderr)
        self.assertTrue((self.state_dir / "mt32-fluidsynth.service.active").exists())
        self.assertFalse((self.state_dir / "munt.service.active").exists())

    def test_engine_mt32_force_and_with_rom(self) -> None:
        (self.state_dir / "mt32-fluidsynth.service.active").touch()
        res_force = self.run_ctl("engine", "set", "mt32", "--force")
        self.assertEqual(res_force.returncode, 0, res_force.stderr)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "mt32")

        res_tog = self.run_ctl("engine", "toggle")
        self.assertEqual(res_tog.returncode, 0, res_tog.stderr)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "fluidsynth")

        (self.rom_dir / "MT32_CONTROL.ROM").write_text("rom", encoding="utf-8")
        res_both = self.run_ctl("engine", "set", "both")
        self.assertEqual(res_both.returncode, 0, res_both.stderr)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "both")

        st = json.loads(self.run_ctl("status", "--json").stdout)
        self.assertIs(st["roms_ready"], True)

        self.assertEqual(self.run_ctl("engine", "set", "standby").returncode, 0)
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "standby")

    def test_sf2_list_get_set_and_traversal_rejected(self) -> None:
        plain = self.run_ctl("sf2", "list")
        self.assertEqual(plain.returncode, 0, plain.stderr)
        self.assertEqual(plain.stdout.strip().splitlines(), ["FluidR3_GM.sf2", "GeneralUser_GS.sf2"])

        as_json = self.run_ctl("sf2", "list", "--json")
        self.assertEqual(as_json.returncode, 0, as_json.stderr)
        self.assertEqual(json.loads(as_json.stdout), ["FluidR3_GM.sf2", "GeneralUser_GS.sf2"])

        res_bad = self.run_ctl("sf2", "set", "../evil.sf2")
        self.assertNotEqual(res_bad.returncode, 0)

        res_set = self.run_ctl("sf2", "set", "GeneralUser_GS.sf2", "--activate")
        self.assertEqual(res_set.returncode, 0, res_set.stderr)
        self.assertEqual(self.run_ctl("sf2", "get").stdout.strip(), "GeneralUser_GS.sf2")
        self.assertTrue((self.state_dir / "mt32-fluidsynth.service.active").exists())

        # Arbitrary extension with RIFF sfbk magic header is detected; .txt and .cfg are ignored
        (self.sf2_dir / "MySynthBank.bin").write_bytes(b"RIFF\x00\x00\x00\x00sfbkLIST")
        (self.sf2_dir / "place-soundfonts-here.txt").write_text("info", encoding="utf-8")
        (self.sf2_dir / "GeneralUser_GS.cfg").write_text("gain = 0.2\n", encoding="utf-8")
        detected = self.run_ctl("sf2", "list").stdout.strip().splitlines()
        self.assertIn("MySynthBank.bin", detected)
        self.assertNotIn("place-soundfonts-here.txt", detected)
        self.assertNotIn("GeneralUser_GS.cfg", detected)

    def test_rom_list_json(self) -> None:
        (self.rom_dir / "MT32_PCM.ROM").write_text("pcm", encoding="utf-8")
        (self.rom_dir / "MT32_CONTROL.ROM").write_text("ctrl", encoding="utf-8")
        res = self.run_ctl("rom", "list", "--json")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(res.stdout), ["MT32_CONTROL.ROM", "MT32_PCM.ROM"])

    def test_rom_sets_get_set_and_state_persistence(self) -> None:
        for fname in [
            "ctrl_cm32l_1_02.rom",
            "pcm_cm32l.rom",
            "ctrl_mt32_1_07.rom",
            "ctrl_mt32_2_07.rom",
            "pcm_mt32.rom",
        ]:
            (self.rom_dir / fname).write_text(fname, encoding="utf-8")

        sets = json.loads(self.run_ctl("rom", "sets", "--json").stdout)
        self.assertEqual([s["id"] for s in sets], ["cm32l", "mt32_old", "mt32_new"])
        self.assertEqual(self.run_ctl("rom", "get").stdout.strip(), "cm32l")

        # Switch to mt32_new and activate
        res = self.run_ctl("rom", "set", "mt32_new", "--activate")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(self.run_ctl("rom", "get").stdout.strip(), "mt32_new")
        self.assertEqual(self.run_ctl("engine", "get").stdout.strip(), "mt32")
        state_txt = self.state_file.read_text(encoding="utf-8")
        self.assertIn("ROM_SET=mt32_new", state_txt)
        self.assertIn("LAST_ENGINE=mt32", state_txt)

        # Switching engine preserves ROM_SET
        self.assertEqual(self.run_ctl("engine", "set", "fluidsynth").returncode, 0)
        state_txt2 = self.state_file.read_text(encoding="utf-8")
        self.assertIn("ROM_SET=mt32_new", state_txt2)
        self.assertIn("LAST_ENGINE=fluidsynth", state_txt2)

        # status --json exposes rom_set and rom_set_label
        st = json.loads(self.run_ctl("status", "--json").stdout)
        self.assertEqual(st["rom_set"], "mt32_new")
        self.assertTrue(st["rom_set_label"])

    def test_volume_normalization_and_validation(self) -> None:
        self.assertEqual(self.run_ctl("volume", "get").stdout.strip(), "75 false")
        self.assertEqual(self.run_ctl("volume", "up", "5").returncode, 0)
        self.assertEqual(self.run_ctl("volume", "down", "10%").returncode, 0)
        self.assertEqual(self.run_ctl("volume", "set", "80").returncode, 0)
        self.assertEqual(self.run_ctl("volume", "set", "toggle").returncode, 0)
        self.assertNotEqual(self.run_ctl("volume", "set", "150").returncode, 0)
        self.assertNotEqual(self.run_ctl("volume", "set", "bogus").returncode, 0)

        calls = self.log_file.read_text(encoding="utf-8")
        self.assertIn("wpctl set-volume -l 1.0 @DEFAULT_AUDIO_SINK@ 5%+", calls)
        self.assertIn("wpctl set-volume -l 1.0 @DEFAULT_AUDIO_SINK@ 10%-", calls)
        self.assertIn("wpctl set-volume -l 1.0 @DEFAULT_AUDIO_SINK@ 80%", calls)
        self.assertIn("wpctl set-mute @DEFAULT_AUDIO_SINK@ toggle", calls)

    def test_sink_commands(self) -> None:
        self.assertEqual(self.run_ctl("sink").stdout.strip(), "Built-in Audio Analog Stereo")
        self.assertEqual(self.run_ctl("sink", "get").stdout.strip(), "Built-in Audio Analog Stereo")

        sinks = json.loads(self.run_ctl("sink", "list", "--json").stdout)
        self.assertEqual(
            sinks,
            [
                {"id": 42, "name": "Built-in Audio Analog Stereo", "default": True},
                {"id": 55, "name": 'USB DAC "Hi-Fi" Output', "default": False},
            ],
        )

        self.assertEqual(self.run_ctl("sink", "set", "55").returncode, 0)
        self.assertIn("wpctl set-default 55", self.log_file.read_text(encoding="utf-8"))
        self.assertNotEqual(self.run_ctl("sink", "set", "abc").returncode, 0)

    def test_midi_list_json(self) -> None:
        res = self.run_ctl("midi", "list", "--json")
        self.assertEqual(res.returncode, 0, res.stderr)
        data = json.loads(res.stdout)
        self.assertIn("inputs", data)
        self.assertIn("outputs", data)
        self.assertTrue(any(p["client"] == 20 and p["port"] == 0 for p in data["inputs"]))
        self.assertTrue(any(p["client"] == 128 and p["port"] == 0 for p in data["outputs"]))


if __name__ == "__main__":
    unittest.main()
