import hashlib
import json
import os
import stat
import subprocess
import tempfile
import unittest
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent
UPDATER_PATH = (
    REPO_ROOT / "packaging" / "core" / "srv" / "mt32-pipewire" / "bin" / "update-mt32-pipewire.sh"
)


def make_exec(path: Path, body: str) -> None:
    path.write_text(body, encoding="utf-8")
    path.chmod(path.stat().st_mode | stat.S_IEXEC)


class TestUpdateScript(unittest.TestCase):
    def _setup_mock_env(self, root: Path, arch: str = "arm64", cur_ver: str = "1.1.0", installed=None):
        if installed is None:
            installed = ["mt32-pipewire-core", "mt32-pipewire-web"]
        bin_dir = root / "bin"
        bin_dir.mkdir(parents=True, exist_ok=True)
        apt_log = root / "apt.log"
        svc_log = root / "svc.log"

        make_exec(
            bin_dir / "dpkg",
            f"""#!/usr/bin/env bash
if [ "$1" = "--print-architecture" ]; then
  echo "{arch}"
  exit 0
fi
if [ "$1" = "--compare-versions" ]; then
  python3 - "$2" "$3" "$4" <<'PY'
import sys
def parse(v):
    v = v.lstrip("v").split("-", 1)[0]
    parts = [int(x) for x in v.split(".")]
    while len(parts) < 3:
        parts.append(0)
    return tuple(parts[:3])
a, op, b = sys.argv[1], sys.argv[2], sys.argv[3]
pa, pb = parse(a), parse(b)
if op == "gt":
    sys.exit(0 if pa > pb else 1)
sys.exit(1)
PY
  exit $?
fi
exit 0
""",
        )

        installed_str = " ".join(installed)
        make_exec(
            bin_dir / "dpkg-query",
            f"""#!/usr/bin/env bash
fmt=""
pkg=""
for arg in "$@"; do
  case "$arg" in
    -f=*) fmt="${{arg#-f=}}" ;;
    mt32-pipewire-*) pkg="$arg" ;;
  esac
done
for p in {installed_str}; do
  if [ "$p" = "$pkg" ]; then
    if [ "$fmt" = '${{Version}}\\n' ] || [ "$fmt" = '${{Version}}' ]; then
      echo "{cur_ver}"
    else
      echo "install ok installed"
    fi
    exit 0
  fi
done
exit 1
""",
        )

        make_exec(
            bin_dir / "apt-get",
            f"""#!/usr/bin/env bash
echo "$@" >> "{apt_log}"
exit 0
""",
        )

        make_exec(
            bin_dir / "runuser",
            f"""#!/usr/bin/env bash
echo "$@" >> "{svc_log}"
exit 0
""",
        )

        env = dict(os.environ)
        env["PATH"] = f"{bin_dir}:{env.get('PATH', '')}"
        env["MT32_SKIP_ROOT_CHECK"] = "1"
        env["MT32_STATUS_FILE"] = str(root / "status.json")
        env["MT32_UPDATE_STATUS_FILE"] = str(root / "status.json")
        env["MT32_UPDATE_LOG_FILE"] = str(root / "update.log")
        env["MT32_UPDATE_LOCK_DIR"] = str(root / "update.lock")
        return env, apt_log, svc_log

    def test_check_json_update_available_up_to_date_and_unsupported(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            api_file = root / "release.json"
            api_file.write_text(
                json.dumps(
                    {
                        "tag_name": "v1.2.0",
                        "html_url": "https://github.com/zejykim/mt32-pipewire/releases/tag/v1.2.0",
                        "published_at": "2026-12-26T00:00:00Z",
                    }
                ),
                encoding="utf-8",
            )

            # 1) Update available
            env, _, _ = self._setup_mock_env(root, arch="arm64", cur_ver="1.1.0")
            env["MT32_UPDATE_API_URL"] = api_file.as_uri()
            res = subprocess.run(
                ["bash", str(UPDATER_PATH), "--check", "--json"],
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res.returncode, 0, res.stderr)
            data = json.loads(res.stdout)
            self.assertTrue(data["update_available"])
            self.assertTrue(data["supported"])
            self.assertEqual(data["current_version"], "1.1.0")
            self.assertEqual(data["latest_version"], "1.2.0")
            self.assertEqual(data["installed_packages"], ["mt32-pipewire-core", "mt32-pipewire-web"])

            # 2) Up to date
            env2, _, _ = self._setup_mock_env(root, arch="amd64", cur_ver="1.2.0")
            env2["MT32_UPDATE_API_URL"] = api_file.as_uri()
            res2 = subprocess.run(
                ["bash", str(UPDATER_PATH), "--check", "--json"],
                env=env2,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res2.returncode, 0, res2.stderr)
            data2 = json.loads(res2.stdout)
            self.assertFalse(data2["update_available"])
            self.assertTrue(data2["supported"])

            # 3) Unsupported armhf
            env3, _, _ = self._setup_mock_env(root, arch="armhf", cur_ver="1.1.0")
            env3["MT32_UPDATE_API_URL"] = api_file.as_uri()
            res3 = subprocess.run(
                ["bash", str(UPDATER_PATH), "--check", "--json"],
                env=env3,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res3.returncode, 0, res3.stderr)
            data3 = json.loads(res3.stdout)
            self.assertFalse(data3["supported"])

    def test_apply_verifies_sha256_and_installs_only_present_packages(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            dl_dir = root / "dl" / "v1.2.0"
            dl_dir.mkdir(parents=True)

            core_deb = dl_dir / "mt32-pipewire-core_1.2.0_arm64.deb"
            web_deb = dl_dir / "mt32-pipewire-web_1.2.0_arm64.deb"
            core_deb.write_bytes(b"fake-core-deb-v1.2.0")
            web_deb.write_bytes(b"fake-web-deb-v1.2.0")

            core_sha = hashlib.sha256(core_deb.read_bytes()).hexdigest()
            web_sha = hashlib.sha256(web_deb.read_bytes()).hexdigest()
            sums = dl_dir / "SHA256SUMS-arm64.txt"
            sums.write_text(
                f"{core_sha}  {core_deb.name}\n{web_sha}  {web_deb.name}\n",
                encoding="utf-8",
            )

            api_file = root / "release.json"
            api_file.write_text(json.dumps({"tag_name": "v1.2.0"}), encoding="utf-8")

            env, apt_log, _ = self._setup_mock_env(
                root,
                arch="arm64",
                cur_ver="1.1.0",
                installed=["mt32-pipewire-core", "mt32-pipewire-web"],
            )
            env["MT32_UPDATE_API_URL"] = api_file.as_uri()
            env["MT32_UPDATE_DOWNLOAD_BASE"] = (root / "dl").as_uri()

            res = subprocess.run(
                ["bash", str(UPDATER_PATH), "--apply"],
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
            apt_calls = apt_log.read_text(encoding="utf-8")
            self.assertIn("--force-confold", apt_calls)
            self.assertIn("mt32-pipewire-core_1.2.0_arm64.deb", apt_calls)
            self.assertIn("mt32-pipewire-web_1.2.0_arm64.deb", apt_calls)
            self.assertNotIn("mt32-pipewire-hat_1.2.0_arm64.deb", apt_calls)

            status = json.loads((root / "status.json").read_text(encoding="utf-8"))
            self.assertEqual(status["state"], "completed")
            self.assertEqual(status["current_version"], "1.2.0")

    def test_apply_aborts_on_sha256_mismatch(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            dl_dir = root / "dl" / "v1.2.0"
            dl_dir.mkdir(parents=True)

            core_deb = dl_dir / "mt32-pipewire-core_1.2.0_arm64.deb"
            core_deb.write_bytes(b"corrupted-bytes")
            sums = dl_dir / "SHA256SUMS-arm64.txt"
            sums.write_text("0" * 64 + f"  {core_deb.name}\n", encoding="utf-8")

            api_file = root / "release.json"
            api_file.write_text(json.dumps({"tag_name": "v1.2.0"}), encoding="utf-8")

            env, apt_log, _ = self._setup_mock_env(
                root,
                arch="arm64",
                cur_ver="1.1.0",
                installed=["mt32-pipewire-core"],
            )
            env["MT32_UPDATE_API_URL"] = api_file.as_uri()
            env["MT32_UPDATE_DOWNLOAD_BASE"] = (root / "dl").as_uri()

            res = subprocess.run(
                ["bash", str(UPDATER_PATH), "--apply"],
                env=env,
                text=True,
                capture_output=True,
                check=False,
            )
            self.assertNotEqual(res.returncode, 0)
            self.assertFalse(apt_log.exists(), "apt-get must not run when SHA-256 fails")
            status = json.loads((root / "status.json").read_text(encoding="utf-8"))
            self.assertEqual(status["state"], "failed")
            self.assertIn("SHA-256", status["message"])


if __name__ == "__main__":
    unittest.main()
