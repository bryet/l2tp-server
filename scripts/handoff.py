"""Run serial, detached Codex handoffs for the current Git worktree (POSIX)."""

import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys
import tempfile
import time


HANDOFF = Path("HANDOFF.md")
PROMPT = """阅读 HANDOFF.md 继续执行
本轮由后台调度。按 AGENTS.md 的「新会话接手」和「后台接续」执行，核对工作区及最近提交。
不要自行提交或再次启动调度器。最终回复请脱敏，最后单独一行写 PIRTEN_DONE 加空格和本次
应提交的仓库相对文件名 JSON 数组（完成），PIRTEN_BLOCKED（阻塞），或仅在已写好新交接
时写 PIRTEN_CONTINUE 加空格和本次应提交的仓库相对文件名 JSON 数组。HANDOFF.md 自动包含。"""
RETRY_DELAYS = (5, 15)


def git(*args):
    return subprocess.check_output(
        ["git", "--literal-pathspecs", *args], stderr=subprocess.DEVNULL
    ).rstrip(b"\n")


def fingerprint():
    if HANDOFF.is_symlink() or not HANDOFF.is_file():
        raise ValueError("缺少有效的 HANDOFF.md")
    data = HANDOFF.read_bytes()
    if not data.strip():
        raise ValueError("HANDOFF.md 为空")
    return hashlib.sha256(data).hexdigest()


def revision():
    return git("rev-parse", "--abbrev-ref", "HEAD"), git("rev-parse", "HEAD")


def changes():
    """Record dirty paths, including staged and untracked files, without reading their contents."""
    result = {}
    status = git("status", "--porcelain=v1", "-z", "--no-renames", "-uall")
    for entry in status.split(b"\0"):
        if entry:
            name = os.fsdecode(entry[3:])
            try:
                info = os.lstat(name)
                stamp = (info.st_ctime_ns, info.st_size)
            except FileNotFoundError:
                stamp = None
            result[name] = (entry[:2], stamp)
    return result


def parse_files(request):
    files = json.loads(request)
    if not isinstance(files, list) or not all(isinstance(p, str) for p in files):
        raise ValueError("交接文件清单格式错误")
    if any(not p or Path(p).is_absolute() for p in files):
        raise ValueError("交接文件清单必须使用非空相对路径")
    return sorted(set(files))


def commit_files(files, before, message, include_handoff):
    # Only accept exact, changed files. In particular, never expand directories or pathspecs.
    paths = sorted(set(files) | ({HANDOFF.name} if include_handoff else set()))
    dirty = changes()
    changed = {name for name, value in dirty.items() if before.get(name) != value}
    unexpected = changed - set(paths)
    if unexpected:
        raise ValueError(f"清单遗漏本轮改动：{', '.join(sorted(unexpected))}")
    for name in paths:
        if name not in dirty or (name in before and name != HANDOFF.name):
            raise ValueError("清单包含非改动文件或本轮开始前的改动，保留现场")
        if dirty[name][0][:1] not in (b" ", b"?") or Path(name).is_dir():
            raise ValueError("清单与已有暂存内容或目录冲突，保留现场")

    git("add", "--", *paths)
    staged = git("diff", "--cached", "--no-renames", "--name-only", "-z", "--", *paths)
    if set(staged.split(b"\0")[:-1]) != set(map(os.fsencode, paths)):
        raise ValueError("暂存结果与交接清单不符")
    git("commit", "--only", "-m", message, "--", *paths)
    return git("rev-parse", "--short", "HEAD").decode()


def commit_handoff(request, before):
    return commit_files(
        parse_files(request), before, "chore: checkpoint task and handoff", True
    )


def log(message):
    print(time.strftime("%Y-%m-%d %H:%M:%S"), message, flush=True)


def supervise(state, run, current, head):
    seen = {current}
    os.environ.pop("CODEX_THREAD_ID", None)
    command = ["codex", "--ask-for-approval", "never", "exec", "--cd", os.getcwd(),
               "--sandbox", "workspace-write", PROMPT]
    while True:
        before = changes()
        for attempt in range(len(RETRY_DELAYS) + 1):
            if (state / "stop").exists():
                log("已暂停")
                return
            if revision() != head or fingerprint() != current or changes() != before:
                raise ValueError("启动前分支、交接文件或工作区发生变化，已停止")
            report = run / f"round-{len(seen)}-{attempt + 1}.txt"
            log(f"启动第 {len(seen)} 轮，第 {attempt + 1} 次，最终回复见 {report.name}")
            # stdout contains just the final answer. Do not capture the tool transcript on stderr.
            with report.open("xb") as output:
                code = subprocess.run(command, stdout=output, stderr=subprocess.DEVNULL).returncode
            if code == 0:
                break
            log(f"Codex 退出码 {code}")
            if code < 0 or attempt == len(RETRY_DELAYS) or (state / "stop").exists():
                log("异常停止，请核对工作区与交接记录后再恢复")
                return
            log(f"{RETRY_DELAYS[attempt]} 秒后检查是否可重试")
            time.sleep(RETRY_DELAYS[attempt])

        lines = report.read_text(encoding="utf-8").strip().splitlines()
        last = lines[-1] if lines else ""
        if last.startswith("PIRTEN_DONE "):
            files = parse_files(last.partition(" ")[2])
            if files:
                if head[0] != b"main" or revision() != head:
                    raise ValueError("未处于原 main 分支提交，无法安全提交")
                commit = commit_files(files, before, "chore: finish task", False)
                log(f"最终改动已提交到本地 main {commit}")
            (state / "done").write_text(current)
            log("任务完成")
            return
        if last == "PIRTEN_BLOCKED":
            log("任务阻塞，等待人工处理")
            return
        if not last.startswith("PIRTEN_CONTINUE "):
            log("没有收到明确的续接指令，已停止")
            return

        updated = fingerprint()
        if updated in seen:
            raise ValueError("交接内容重复，已停止")
        if head[0] != b"main" or revision() != head:
            raise ValueError("未处于原 main 分支提交，无法安全提交")
        commit = commit_handoff(last.partition(" ")[2], before)
        log(f"交接已提交到本地 main {commit}")
        current, head = updated, revision()
        seen.add(current)


def launch(state, current, head):
    run = Path(tempfile.mkdtemp(prefix=time.strftime("%Y%m%d-%H%M%S-"), dir=state))
    logfile = run / "events.log"
    with logfile.open("xb") as output, open(os.devnull, "rb") as inp:
        (state / "latest").write_text(run.name)
        # The child inherits the open flock. Closing the parent's descriptor leaves it held.
        signal.signal(signal.SIGHUP, signal.SIG_IGN)
        pid = os.fork()
        if pid:
            print(f"后台调度已启动，PID {pid}，日志 {logfile}")
            return
        os.setsid()
        os.dup2(inp.fileno(), 0)
        os.dup2(output.fileno(), 1)
        os.dup2(output.fileno(), 2)
    log(f"后台调度 PID {os.getpid()}")
    try:
        supervise(state, run, current, head)
    except subprocess.CalledProcessError as exc:
        log(f"git {exc.cmd[2]} 失败，退出码 {exc.returncode}，已停止并保留现场")
    except (OSError, ValueError) as exc:
        log(f"已停止，{exc}")


def main():
    parser = argparse.ArgumentParser(description="本地 Codex 后台交接")
    parser.add_argument("action", nargs="?", default="start", choices=("start", "status", "stop", "resume"))
    action = parser.parse_args().action
    os.umask(0o077)
    os.chdir(os.fsdecode(git("rev-parse", "--show-toplevel")))
    state = Path(os.fsdecode(git("rev-parse", "--absolute-git-dir"))) / "pirten-handoff"
    state.mkdir(exist_ok=True)
    stop = state / "stop"
    if action == "stop":
        stop.touch()
        print("已暂停后续启动，当前轮可正常收尾。使用 resume 恢复。")
        return

    with (state / "lock").open("a") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            running = False
        except BlockingIOError:
            running = True
        if action == "status" or running:
            print("后台调度运行中" if running else "后台调度未运行")
            if stop.exists():
                print("已暂停后续启动")
            if (state / "latest").exists():
                path = state / (state / "latest").read_text() / "events.log"
                print(f"日志 {path}")
                lines = path.read_text().splitlines()
                if lines:
                    print(lines[-1])
            return
        if stop.exists() and action != "resume":
            print("自动续接已暂停，使用 resume 恢复。")
            return
        if not shutil.which("codex"):
            sys.exit("找不到 codex 命令，无法自动续接。")
        current = fingerprint()
        if (state / "done").exists() and (state / "done").read_text() == current:
            print("该交接任务已完成，跳过重复启动。")
            return
        head = revision()
        if action == "resume":
            stop.unlink(missing_ok=True)
        launch(state, current, head)


if __name__ == "__main__":
    try:
        main()
    except subprocess.CalledProcessError as exc:
        sys.exit(f"git {exc.cmd[2]} 失败，请检查当前仓库和提交记录。")
    except (OSError, ValueError) as exc:
        sys.exit(str(exc))
