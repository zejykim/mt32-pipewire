import re
import subprocess
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent


class TestPackagingScripts(unittest.TestCase):
    def test_hat_postinst_cmdline_regex_handles_all_positions(self) -> None:
        postinst = (REPO_ROOT / "packaging" / "hat" / "DEBIAN" / "postinst").read_text(
            encoding="utf-8"
        )
        m = re.search(r"sed -i -E '([^']+)' \"\$CMDLINE_TXT\"", postinst)
        self.assertIsNotNone(m, "Expected portable sed -i -E expression in hat postinst")
        expr = m.group(1)

        cases = [
            (
                "console=serial0,115200 root=/dev/mmcblk0p2 rootwait",
                "root=/dev/mmcblk0p2 rootwait",
            ),
            (
                "dwc_otg.lpm_enable=0 console=serial0,115200 console=tty1 root=/dev/mmcblk0p2",
                "dwc_otg.lpm_enable=0 console=tty1 root=/dev/mmcblk0p2",
            ),
            (
                "console=tty1 root=/dev/mmcblk0p2 console=serial0,115200",
                "console=tty1 root=/dev/mmcblk0p2",
            ),
        ]
        for raw, expected in cases:
            res = subprocess.run(
                ["sed", "-E", expr],
                input=raw,
                text=True,
                capture_output=True,
                check=True,
            )
            self.assertEqual(res.stdout.strip(), expected)

    def test_all_expected_packaging_files_exist(self) -> None:
        expected = [
            "install.sh",
            "uninstall.sh",
            "setup-nginx.sh",
            "packaging/core/DEBIAN/conffiles",
            "packaging/core/DEBIAN/postinst",
            "packaging/core/DEBIAN/prerm",
            "packaging/core/DEBIAN/postrm",
            "packaging/core/etc/ld.so.conf.d/mt32-pipewire.conf",
            "packaging/core/etc/security/limits.d/99-mt32-pipewire-realtime.conf",
            "packaging/core/etc/mt32-pipewire/fluidsynth.env",
            "packaging/core/usr/lib/systemd/user/mt32-fluidsynth.service",
            "packaging/core/usr/lib/systemd/user/munt.service",
            "packaging/core/usr/lib/systemd/user/midi-auto-connect.service",
            "packaging/core/srv/mt32-pipewire/bin/configure-pipewire-rates.sh",
            "packaging/core/srv/mt32-pipewire/bin/run-fluidsynth.sh",
            "packaging/core/srv/mt32-pipewire/bin/run-munt.sh",
            "packaging/core/srv/mt32-pipewire/bin/midi-auto-connect.sh",
            "packaging/core/srv/mt32-pipewire/bin/update-mt32-pipewire.sh",
            "packaging/core/srv/mt32-pipewire/bin/midi-ctl",
            "packaging/hat/DEBIAN/conffiles",
            "packaging/hat/DEBIAN/postinst",
            "packaging/hat/DEBIAN/prerm",
            "packaging/hat/etc/mt32-pipewire/hat.conf",
            "packaging/hat/usr/lib/systemd/user/uart-midi.service",
            "packaging/hat/usr/lib/systemd/user/midi-panel.service",
            "packaging/hat/srv/mt32-pipewire/bin/midi-panel.py",
            "packaging/web/DEBIAN/conffiles",
            "packaging/web/DEBIAN/postinst",
            "packaging/web/DEBIAN/prerm",
            "packaging/web/etc/mt32-pipewire/web.env",
            "packaging/web/usr/lib/systemd/user/midi-dashboard.service",
        ]
        for rel in expected:
            self.assertTrue((REPO_ROOT / rel).is_file(), f"Missing {rel}")

    def test_srv_install_dir_references(self) -> None:
        ld_conf = (
            REPO_ROOT / "packaging" / "core" / "etc" / "ld.so.conf.d" / "mt32-pipewire.conf"
        ).read_text(encoding="utf-8")
        self.assertEqual(ld_conf.strip(), "/srv/mt32-pipewire/lib")

        units = [
            "packaging/core/usr/lib/systemd/user/mt32-fluidsynth.service",
            "packaging/core/usr/lib/systemd/user/munt.service",
            "packaging/core/usr/lib/systemd/user/midi-auto-connect.service",
            "packaging/hat/usr/lib/systemd/user/uart-midi.service",
            "packaging/hat/usr/lib/systemd/user/midi-panel.service",
            "packaging/web/usr/lib/systemd/user/midi-dashboard.service",
        ]
        for rel in units:
            text = (REPO_ROOT / rel).read_text(encoding="utf-8")
            if rel.endswith("midi-panel.service"):
                self.assertIn("WorkingDirectory=%t", text, rel)
                self.assertIn("Environment=GPIOZERO_PIN_FACTORY=lgpio", text, rel)
            else:
                self.assertIn("WorkingDirectory=/srv/mt32-pipewire", text, rel)
            self.assertIn("/srv/mt32-pipewire/bin/", text, rel)

    def test_install_and_uninstall_help(self) -> None:
        inst = subprocess.run(
            ["bash", str(REPO_ROOT / "install.sh"), "--help"],
            text=True,
            capture_output=True,
            check=False,
        )
        self.assertEqual(inst.returncode, 0, inst.stderr)
        self.assertIn("/srv/mt32-pipewire", inst.stdout)

        uninst = subprocess.run(
            ["bash", str(REPO_ROOT / "uninstall.sh"), "--help"],
            text=True,
            capture_output=True,
            check=False,
        )
        self.assertEqual(uninst.returncode, 0, uninst.stderr)
        self.assertIn("--purge-data", uninst.stdout)

    def test_configure_pipewire_rates(self) -> None:
        import os
        import tempfile

        script = REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "configure-pipewire-rates.sh"

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sys_dir = root / "sys"
            user_dir = root / "user"
            out_file = sys_dir / "10-mt32-pipewire.conf"
            sys_dir.mkdir()
            user_dir.mkdir()

            env = dict(os.environ)
            env.update(
                {
                    "PW_OUT_FILE": str(out_file),
                    "PW_SYS_CONF_DIR": str(sys_dir),
                    "PW_USER_CONF_DIR": str(user_dir),
                }
            )

            # 1) Standalone host (no existing configs)
            res = subprocess.run(["bash", str(script)], env=env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            txt = out_file.read_text(encoding="utf-8")
            self.assertIn("default.clock.rate          = 48000", txt)
            self.assertIn("default.clock.allowed-rates = [ 44100 48000 ]", txt)
            self.assertIn("default.clock.min-quantum   = 128", txt)

            # 2) music-dashboard host (10-rate.conf with 44100 + high-res rates)
            (user_dir / "10-rate.conf").write_text(
                "context.properties = {\n"
                "    default.clock.rate = 44100\n"
                "    default.clock.allowed-rates = [ 44100 48000 88200 96000 176400 192000 384000 ]\n"
                "}\n",
                encoding="utf-8",
            )
            res = subprocess.run(["bash", str(script), "--force"], env=env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            txt = out_file.read_text(encoding="utf-8")
            self.assertIn("default.clock.rate          = 44100", txt)
            self.assertIn(
                "default.clock.allowed-rates = [ 44100 48000 88200 96000 176400 192000 384000 ]",
                txt,
            )
            self.assertIn("default.clock.min-quantum   = 128", txt)

            # 3) Custom DAC host with lower min-quantum and non-44.1 rate
            (user_dir / "10-rate.conf").write_text(
                "context.properties = {\n"
                "    default.clock.rate = 96000\n"
                "    default.clock.allowed-rates = [ 48000 96000 ]\n"
                "    default.clock.min-quantum = 64\n"
                "}\n",
                encoding="utf-8",
            )
            res = subprocess.run(["bash", str(script), "--force"], env=env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            txt = out_file.read_text(encoding="utf-8")
            self.assertIn("default.clock.rate          = 96000", txt)
            self.assertIn("default.clock.allowed-rates = [ 44100 48000 96000 ]", txt)
            self.assertIn("default.clock.min-quantum   = 64", txt)

            # 4) Respects unmanaged manual override without --force
            out_file.write_text("# manual user override\n", encoding="utf-8")
            res = subprocess.run(["bash", str(script)], env=env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual(out_file.read_text(encoding="utf-8"), "# manual user override\n")

    def test_run_munt_stages_mt32pi_and_classic_roms(self) -> None:
        import os
        import tempfile

        script = REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "run-munt.sh"

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            rom_dir = root / "roms"
            stage_dir = root / "stage"
            rom_dir.mkdir()

            env = dict(os.environ)
            env.update(
                {
                    "MT32_ROM_DIR": str(rom_dir),
                    "MT32_ROM_STAGE_DIR": str(stage_dir),
                }
            )

            # 1) mt32-pi naming convention
            for fname in [
                "ctrl_cm32l_1_02.rom",
                "pcm_cm32l.rom",
                "ctrl_mt32_1_07.rom",
                "ctrl_mt32_2_07.rom",
                "pcm_mt32.rom",
            ]:
                (rom_dir / fname).write_text(fname, encoding="utf-8")

            res = subprocess.run(["bash", str(script), "--stage-only"], env=env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual((stage_dir / "CM32L_CONTROL.ROM").resolve().name, "ctrl_cm32l_1_02.rom")
            self.assertEqual((stage_dir / "CM32L_PCM.ROM").resolve().name, "pcm_cm32l.rom")
            self.assertEqual((stage_dir / "MT32_CONTROL.ROM").resolve().name, "ctrl_mt32_1_07.rom")
            self.assertEqual((stage_dir / "MT32_PCM.ROM").resolve().name, "pcm_mt32.rom")

            # 2) Classic Munt naming
            for f in rom_dir.iterdir():
                f.unlink()
            (rom_dir / "MT32_CONTROL.ROM").write_text("ctrl", encoding="utf-8")
            (rom_dir / "MT32_PCM.ROM").write_text("pcm", encoding="utf-8")
            res = subprocess.run(["bash", str(script), "--stage-only"], env=env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual((stage_dir / "MT32_CONTROL.ROM").resolve().name, "MT32_CONTROL.ROM")
            self.assertEqual((stage_dir / "MT32_PCM.ROM").resolve().name, "MT32_PCM.ROM")
            self.assertFalse((stage_dir / "CM32L_CONTROL.ROM").exists())

            # 3) Incomplete ROM set (control only) exits non-zero
            (rom_dir / "MT32_PCM.ROM").unlink()
            res = subprocess.run(["bash", str(script), "--stage-only"], env=env, text=True, capture_output=True, check=False)
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("ROM", res.stderr)

    def test_run_munt_respects_selected_rom_set(self) -> None:
        import os
        import tempfile

        script = REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "run-munt.sh"

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            rom_dir = root / "roms"
            stage_dir = root / "stage"
            state_file = root / "state.env"
            rom_dir.mkdir()

            for fname in [
                "ctrl_cm32l_1_02.rom",
                "pcm_cm32l.rom",
                "ctrl_mt32_1_07.rom",
                "ctrl_mt32_2_07.rom",
                "pcm_mt32.rom",
            ]:
                (rom_dir / fname).write_text(fname, encoding="utf-8")

            base_env = dict(os.environ)
            base_env.update(
                {
                    "MT32_ROM_DIR": str(rom_dir),
                    "MT32_ROM_STAGE_DIR": str(stage_dir),
                    "MT32_STATE_FILE": str(state_file),
                }
            )

            # 1) MT32_ROM_SET=cm32l stages only CM-32L
            env_cm = dict(base_env, MT32_ROM_SET="cm32l")
            res = subprocess.run(["bash", str(script), "--stage-only"], env=env_cm, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual((stage_dir / "CM32L_CONTROL.ROM").resolve().name, "ctrl_cm32l_1_02.rom")
            self.assertFalse((stage_dir / "MT32_CONTROL.ROM").exists())

            # 2) MT32_ROM_SET=mt32_old stages only MT-32 Old
            env_old = dict(base_env, MT32_ROM_SET="mt32_old")
            res = subprocess.run(["bash", str(script), "--stage-only"], env=env_old, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual((stage_dir / "MT32_CONTROL.ROM").resolve().name, "ctrl_mt32_1_07.rom")
            self.assertFalse((stage_dir / "CM32L_CONTROL.ROM").exists())

            # 3) state.env ROM_SET=mt32_new stages only MT-32 New
            state_file.write_text("LAST_ENGINE=mt32\nROM_SET=mt32_new\n", encoding="utf-8")
            res = subprocess.run(["bash", str(script), "--stage-only"], env=base_env, text=True, capture_output=True, check=False)
            self.assertEqual(res.returncode, 0, res.stderr)
            self.assertEqual((stage_dir / "MT32_CONTROL.ROM").resolve().name, "ctrl_mt32_2_07.rom")
            self.assertFalse((stage_dir / "CM32L_CONTROL.ROM").exists())

    def test_run_fluidsynth_loads_companion_cfg(self) -> None:
        import os
        import tempfile

        script = REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "run-fluidsynth.sh"

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sf2_dir = root / "soundfonts"
            sf2_dir.mkdir()
            sf2 = sf2_dir / "GeneralUser GS v1.511.sf2"
            cfg = sf2_dir / "GeneralUser GS v1.511.cfg"
            link = root / "current.sf2"
            missing_env = root / "no-such.env"

            sf2.write_bytes(b"RIFF\x00\x00\x00\x00sfbk")
            link.symlink_to(sf2)

            env = dict(os.environ)
            env.update(
                {
                    "MT32_FLUIDSYNTH_ENV": str(missing_env),
                    "MT32_SF2_LINK": str(link),
                }
            )

            # 1) No companion .cfg -> no extra -o flags
            res_plain = subprocess.run(
                ["bash", str(script), "--print-args"],
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res_plain.returncode, 0, res_plain.stderr)
            args_plain = res_plain.stdout.splitlines()
            self.assertNotIn("synth.gain=0.2", args_plain)
            self.assertEqual(args_plain[-1], str(link))

            # 2) Exact GeneralUser GS v1.511.cfg content via symlink with spaces
            cfg.write_text(
                "# The following settings are recommended for GeneralUser GS by its author.\n"
                "gain = 0.2\n"
                "\n"
                "reverb = on\n"
                "reverb_damping = 0.19\n"
                "reverb_level = 0.5\n"
                "reverb_room_size = 0.7\n"
                "reverb_width = 0.75\n"
                "\n"
                "chorus = on\n"
                "chorus_depth = 4.5\n"
                "chorus_level = 0.5\n"
                "chorus_voices = 3\n"
                "chorus_speed = 0.35\n",
                encoding="utf-8",
            )
            res_cfg = subprocess.run(
                ["bash", str(script), "--print-args"],
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res_cfg.returncode, 0, res_cfg.stderr)
            args_cfg = res_cfg.stdout.splitlines()
            expected_opts = [
                "-o", "synth.gain=0.2",
                "-o", "synth.reverb.active=1",
                "-o", "synth.reverb.damp=0.19",
                "-o", "synth.reverb.level=0.5",
                "-o", "synth.reverb.room-size=0.7",
                "-o", "synth.reverb.width=0.75",
                "-o", "synth.chorus.active=1",
                "-o", "synth.chorus.depth=4.5",
                "-o", "synth.chorus.level=0.5",
                "-o", "synth.chorus.nr=3",
                "-o", "synth.chorus.speed=0.35",
                str(link),
            ]
            self.assertEqual(args_cfg[-len(expected_opts):], expected_opts)

            # 3) Malformed values are skipped safely; valid values remain
            cfg.write_text(
                "[fluidsynth]\n"
                "gain = notanumber\n"
                "reverb = off\n"
                "polyphony = 128\n"
                "unknown_key = foo\n",
                encoding="utf-8",
            )
            res_bad = subprocess.run(
                ["bash", str(script), "--print-args"],
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res_bad.returncode, 0, res_bad.stderr)
            self.assertIn("잘못된 설정 값 무시", res_bad.stderr)
            args_bad = res_bad.stdout.splitlines()
            self.assertEqual(
                args_bad[-5:],
                ["-o", "synth.reverb.active=0", "-o", "synth.polyphony=128", str(link)],
            )

    def test_license_and_vendor_packaging_compliance(self) -> None:
        license_text = (REPO_ROOT / "LICENSE").read_text(encoding="utf-8").strip()
        self.assertTrue(license_text.startswith("GNU AFFERO GENERAL PUBLIC LICENSE"))
        self.assertIn("Version 3, 19 November 2007", license_text)
        self.assertIn("END OF TERMS AND CONDITIONS", license_text)
        self.assertNotIn("Third-party vendored", license_text)
        self.assertNotIn("---", license_text)

        gitattrs = (REPO_ROOT / ".gitattributes").read_text(encoding="utf-8")
        self.assertIn("vendor/** linguist-vendored", gitattrs)

        self.assertTrue((REPO_ROOT / "VERSIONS.txt").is_file())
        self.assertTrue((REPO_ROOT / "vendor" / "munt" / "mt32emu").is_dir())
        self.assertTrue((REPO_ROOT / "vendor" / "munt" / "mt32emu_alsadrv").is_dir())
        self.assertTrue((REPO_ROOT / "vendor" / "bento_ttymidi").is_dir())
        self.assertTrue(list((REPO_ROOT / "vendor" / "munt").rglob("COPYING*")))
        self.assertTrue(list((REPO_ROOT / "vendor" / "bento_ttymidi").rglob("LICENSE*")))

        build_sh = (REPO_ROOT / "build-mt32-pipewire.sh").read_text(encoding="utf-8")
        self.assertIn("Copyright: 2026 Kim Jinyoung", build_sh)
        self.assertIn("License: AGPL-3.0-only", build_sh)
        self.assertIn("python3-smbus2", build_sh)
        self.assertNotRegex(build_sh, r"python3-smbus\b")
        self.assertIn('$PKG_DIR/usr/share/doc/$PKG_NAME/copyright', build_sh)
        self.assertIn('$PKG_DIR$INSTALL_DIR/THIRD_PARTY_LICENSES.md', build_sh)
        self.assertIn('$PKG_DIR/usr/share/doc/$PKG_NAME/munt/', build_sh)
        self.assertIn('$PKG_DIR/usr/share/doc/$PKG_NAME/bento_ttymidi/', build_sh)

    def test_update_sudoers_restricted_and_validated(self) -> None:
        postinst = (REPO_ROOT / "packaging" / "core" / "DEBIAN" / "postinst").read_text(
            encoding="utf-8"
        )
        self.assertIn("/etc/sudoers.d/mt32-pipewire-update", postinst)
        self.assertIn("visudo -cf", postinst)
        self.assertIn(
            "%audio ALL=(root) NOPASSWD: /srv/mt32-pipewire/bin/update-mt32-pipewire.sh --apply",
            postinst,
        )
        self.assertIn(
            "%audio ALL=(root) NOPASSWD: /srv/mt32-pipewire/bin/update-mt32-pipewire.sh --apply-bg",
            postinst,
        )
        self.assertNotIn("update-mt32-pipewire.sh *", postinst)

        postrm = (REPO_ROOT / "packaging" / "core" / "DEBIAN" / "postrm").read_text(
            encoding="utf-8"
        )
        self.assertIn("/etc/sudoers.d/mt32-pipewire-update", postrm)


if __name__ == "__main__":
    unittest.main()
