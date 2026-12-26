import os
import stat
import subprocess
import tempfile
import textwrap
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
AUTO_CONNECT = REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "midi-auto-connect.sh"


class TestMidiAutoConnect(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.bin_dir = self.root / "bin"
        self.bin_dir.mkdir()
        self.log_file = self.root / "aconnect.log"
        self.log_file.write_text("", encoding="utf-8")

        fake_aconnect = self.bin_dir / "aconnect"
        fake_aconnect.write_text(
            textwrap.dedent(
                """
                #!/usr/bin/env bash
                if [ "${1:-}" = "-o" ] && [ "${2:-}" = "-l" ]; then
                  printf '%s\\n' "$FAKE_ACONNECT_OUT"
                elif [ "${1:-}" = "-i" ] && [ "${2:-}" = "-l" ]; then
                  printf '%s\\n' "$FAKE_ACONNECT_IN"
                else
                  echo "$*" >> "$FAKE_ACONNECT_LOG"
                fi
                """
            ).lstrip(),
            encoding="utf-8",
        )
        fake_aconnect.chmod(fake_aconnect.stat().st_mode | stat.S_IXUSR)

        self.inputs = textwrap.dedent(
            """
            client 0: 'System' [type=kernel]
                0 'Timer           '
            client 14: 'Midi Through' [type=kernel]
                0 'Midi Through Port-0'
            client 20: 'USB MIDI Adapter' [type=kernel,card=1]
                0 'USB MIDI Adapter MIDI 1'
            client 128: 'FLUID Synth (1000)' [type=user,pid=1000]
                0 'Synth input port'
            client 129: 'MT-32' [type=user,pid=1001]
                0 'Standard'
            client 130: 'PipeWire-MIDI-Bridge' [type=user,pid=1002]
                0 'Bridge In'
            client 131: 'ttymidi' [type=user,pid=1003]
                0 'MIDI in'
            """
        ).strip()

    def tearDown(self) -> None:
        self.tmp.cleanup()

    def _run_once(self, outputs: str) -> list[str]:
        self.log_file.write_text("", encoding="utf-8")
        env = dict(os.environ)
        env.update(
            {
                "PATH": f"{self.bin_dir}:{os.environ['PATH']}",
                "FAKE_ACONNECT_IN": self.inputs,
                "FAKE_ACONNECT_OUT": outputs,
                "FAKE_ACONNECT_LOG": str(self.log_file),
            }
        )
        res = subprocess.run(
            ["bash", str(AUTO_CONNECT), "--once"],
            env=env,
            text=True,
            capture_output=True,
            check=False,
        )
        self.assertEqual(res.returncode, 0, res.stderr)
        return [ln for ln in self.log_file.read_text(encoding="utf-8").splitlines() if ln.strip()]

    def test_single_mt32_connects_only_hardware_ports(self) -> None:
        out = "client 129: 'MT-32' [type=user]\n    0 'Standard'"
        calls = self._run_once(out)
        self.assertEqual(calls, ["14:0 129:0", "20:0 129:0", "131:0 129:0"])

    def test_single_fluidsynth_connects_only_hardware_ports(self) -> None:
        out = "client 128: 'FLUID Synth (1000)' [type=user]\n    0 'Synth input port'"
        calls = self._run_once(out)
        self.assertEqual(calls, ["14:0 128:0", "20:0 128:0", "131:0 128:0"])

    def test_both_mode_connects_to_both_synths(self) -> None:
        out = textwrap.dedent(
            """
            client 128: 'FLUID Synth (1000)' [type=user]
                0 'Synth input port'
            client 129: 'MT-32' [type=user]
                0 'Standard'
            """
        ).strip()
        calls = self._run_once(out)
        self.assertEqual(
            calls,
            ["14:0 128:0", "20:0 128:0", "131:0 128:0", "14:0 129:0", "20:0 129:0", "131:0 129:0"],
        )

    def test_no_synth_produces_no_connections(self) -> None:
        out = "client 14: 'Midi Through' [type=kernel]\n    0 'Midi Through Port-0'"
        calls = self._run_once(out)
        self.assertEqual(calls, [])


if __name__ == "__main__":
    unittest.main()
