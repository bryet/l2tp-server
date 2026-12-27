"""Integration checks for the launcher. Only a temporary Git repository and fake Codex are used."""

import os
from pathlib import Path
import subprocess
import tempfile
import time
import unittest


LAUNCHER = Path(__file__).resolve().with_name("continue-handoff.sh")


class HandoffTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory(prefix="handoff test ")
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.repo = self.root / "working tree"
        self.repo.mkdir()
        self.state = self.repo / ".git/pirten-handoff"
        self.env = dict(os.environ, PATH=f"{self.root}:/usr/bin:/bin", CODEX_THREAD_ID="old",
                        GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1",
                        PIRTEN_HANDOFF_AUTO_CONTINUE="1")
        self.git("init", "-q", "-b", "main")
        self.git("config", "user.name", "handoff test")
        self.git("config", "user.email", "handoff@example.invalid")
        self.handoff = self.repo / "HANDOFF.md"
        self.handoff.write_text("first\n")
        (self.repo / "delete me").touch()
        self.git("add", ".")
        self.git("commit", "-qm", "initial")

    def git(self, *args):
        return subprocess.check_output(["git", *args], cwd=self.repo, env=self.env, text=True).strip()

    def launch(self, *args, check=True):
        return subprocess.run([LAUNCHER, *args], cwd=self.repo, env=self.env, timeout=5,
                              text=True, capture_output=True, check=check)

    def fake(self, body):
        codex = self.root / "codex"
        codex.write_text("""#!/usr/bin/env bash
set -eu
[[ -z ${CODEX_THREAD_ID+x} ]]
[[ "$1 $2 $3 $4" = "--ask-for-approval never exec --cd" && "$5" = "$PWD" ]]
[[ "$6 $7" = "--sandbox workspace-write" && "$8" = '阅读 HANDOFF.md 继续执行'* && $# = 8 ]]
echo called >> ../calls
""" + body)
        codex.chmod(0o700)

    def wait(self, seconds=5):
        deadline = time.monotonic() + seconds
        while "后台调度未运行" not in self.launch("status").stdout:
            if time.monotonic() > deadline:
                self.fail("background worker timed out")
            time.sleep(0.1)
        run = self.state / (self.state / "latest").read_text()
        return (run / "events.log").read_text()

    def test_serial_continuation_and_scoped_commit(self):
        (self.repo / "staged").touch()
        self.git("add", "staged")
        (self.repo / "unrelated").touch()
        self.fake("""
if grep -q first HANDOFF.md; then
    echo second > HANDOFF.md
    echo data > 'new [1]'
    unlink 'delete me'
    echo 'PIRTEN_CONTINUE ["new [1]", "delete me"]'
else
    git show HEAD:HANDOFF.md | grep -q second
    echo final > completed
    echo 'PIRTEN_DONE ["completed"]'
fi
""")
        self.launch()
        self.assertIn("任务完成", self.wait())
        self.assertEqual(self.git("diff", "--cached", "--name-only"), "staged")
        self.assertEqual(self.git("ls-tree", "-r", "--name-only", "HEAD"), "HANDOFF.md\ncompleted\nnew [1]")
        self.assertTrue((self.repo / "unrelated").exists())
        self.assertIn("跳过重复启动", self.launch().stdout)
        self.assertEqual((self.root / "calls").read_text().count("called"), 2)

    def test_lock_stop_and_resume(self):
        self.fake("""
while [[ ! -f ../ready ]]; do sleep 0.05; done
if grep -q first HANDOFF.md; then
    echo next > HANDOFF.md
    echo 'PIRTEN_CONTINUE []'
else
    echo PIRTEN_BLOCKED
fi
""")
        self.launch()
        self.assertIn("运行中", self.launch().stdout)
        self.launch("stop")
        (self.root / "ready").touch()
        self.assertIn("已暂停", self.wait())
        self.assertIn("已暂停", self.launch().stdout)
        self.launch("resume")
        self.assertIn("任务阻塞", self.wait())
        self.assertEqual((self.root / "calls").read_text().count("called"), 2)

    def test_unchanged_and_invalid_requests(self):
        self.fake("echo 'PIRTEN_CONTINUE []'")
        self.launch()
        self.assertIn("交接内容重复", self.wait())
        self.fake("echo second > HANDOFF.md; echo 'PIRTEN_CONTINUE [\".\"]'")
        self.launch()
        self.assertIn("非改动文件", self.wait())
        self.fake("echo 'ordinary response'")
        self.launch()
        self.assertIn("没有收到明确", self.wait())
        self.assertEqual(self.git("rev-list", "--count", "HEAD"), "1")

    def test_protect_existing_work(self):
        (self.repo / "user").write_text("original")
        self.git("add", "user")
        self.fake("echo next > HANDOFF.md; echo 'PIRTEN_CONTINUE [\"user\"]'")
        self.launch()
        self.assertIn("本轮开始前", self.wait())
        self.assertEqual(self.git("diff", "--cached", "--name-only"), "user")
        self.assertEqual(self.git("rev-list", "--count", "HEAD"), "1")

    def test_disabled_and_missing_handoff(self):
        self.fake("exit 1")
        self.env["PIRTEN_HANDOFF_AUTO_CONTINUE"] = "0"
        self.assertIn("跳过", self.launch().stdout)
        self.env["PIRTEN_HANDOFF_AUTO_CONTINUE"] = "1"
        self.handoff.unlink()
        self.assertNotEqual(self.launch(check=False).returncode, 0)
        self.assertFalse((self.root / "calls").exists())

    def test_bounded_retries(self):
        self.fake("exit 7")
        self.launch()
        log = self.wait(seconds=30)
        self.assertEqual(log.count("退出码 7"), 3)
        self.assertIn("异常停止", log)


if __name__ == "__main__":
    unittest.main()
