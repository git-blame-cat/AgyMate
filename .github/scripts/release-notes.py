#!/usr/bin/env python3
"""统一更新日志生成器（方案 A：纯确定性规则 + 人机分离）。

用法：
  python3 generate_release_notes.py \
    [--current-tag v1.0.1] \
    [--prev-tag v1.0.0] \
    [--tag-prefix v] \
    [--paths app modules] \
    [--override docs/releases/1.0.1.md] \
    [--header v1.0.1] \
    [--max-items 12] \
    [--fallback '常规稳定性与构建维护更新'] \
    [--output /tmp/release-notes.txt]
"""

from __future__ import annotations

import argparse
import json
import os
import pathlib
import re
import subprocess
import sys

SKIP_TYPES = {"ci", "build", "chore", "docs", "test", "tests", "style", "revert"}
SKIP_SCOPES = {"ci", "build", "chore", "docs", "doc", "test", "tests", "style", "signing", "release", "deps", "workflow"}
SKIP_PREFIXES = ("merge ", "revert ", "bump version", "release ", "wip")
IGNORED_TAG_PREFIXES = ("updates", "ci-", "official-plugins-", "assets-", "rules-", "substore-", "toolchain-", "dev")

COMMIT_PREFIX_RE = re.compile(r"^([a-zA-Z]+)(?:\(([^)]*)\))?!?:\s*(.+)$")
LEADING_VER_RE = re.compile(r"^v?\d+\.\d+(?:\.\d+)*\s*[:：\-—]?\s*")
TRAILING_VER_RE = re.compile(r"\s*[\(（]v?\d+\.\d+(?:\.\d+)*[\)）]\s*$")
TRAILING_BUMP_RE = re.compile(
    r"(?:[，,、；;]\s*|\s*并\s*)(?:升级?(?:版本号)?至|升至|发布)\s*v?\d+\.\d+(?:\.\d+)*\s*$"
)


def run_cmd(args: list[str], cwd: str | None = None) -> str:
    try:
        out = subprocess.check_output(args, cwd=cwd, stderr=subprocess.DEVNULL, text=True)
        return out.strip()
    except Exception:
        return ""


def run_git(args: list[str], cwd: str | None = None) -> str:
    return run_cmd(["git", *args], cwd=cwd)


def commit_exists(ref: str, cwd: str | None) -> bool:
    return bool(ref and run_git(["rev-parse", "--verify", "--quiet", f"{ref}^{{commit}}"], cwd))


def is_release_tag(tag: str, current_tag: str | None, tag_prefix: str | None) -> bool:
    if not tag or tag == current_tag:
        return False
    low = tag.lower()
    if any(low == p or low.startswith(p) for p in IGNORED_TAG_PREFIXES):
        return False
    if tag_prefix and not tag.startswith(tag_prefix):
        return False
    return True


def resolve_prev_ref(
    prev_tag: str | None,
    current_tag: str | None,
    tag_prefix: str | None,
    cwd: str | None,
) -> str:
    if prev_tag and commit_exists(prev_tag, cwd):
        return prev_tag

    # CI 环境下优先查询 GitHub 线上上一个正式 Release tag，避免本地未同步或非发布 tag 干扰
    repo = os.environ.get("GITHUB_REPOSITORY", "").strip()
    token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN") or ""
    if repo and token:
        raw = run_cmd(
            [
                "gh", "release", "list",
                "--repo", repo,
                "--exclude-drafts",
                "--exclude-pre-releases",
                "--limit", "15",
                "--json", "tagName",
            ],
            cwd=cwd,
        )
        if raw:
            try:
                for item in json.loads(raw):
                    cand = str(item.get("tagName") or "").strip()
                    if is_release_tag(cand, current_tag, tag_prefix) and commit_exists(cand, cwd):
                        return cand
            except Exception:
                pass

    # 本地/离线或 gh 不可用时，按祖先标签依次回溯
    tags_raw = run_git(["tag", "--merged", "HEAD^", "--sort=-creatordate"], cwd)
    for cand in tags_raw.splitlines():
        cand = cand.strip()
        if is_release_tag(cand, current_tag, tag_prefix) and commit_exists(cand, cwd):
            return cand
    return ""


def classify_and_clean(subject: str) -> tuple[str, str] | None:
    s = subject.strip()
    if not s:
        return None
    low = s.lower()
    if any(low.startswith(p) for p in SKIP_PREFIXES):
        return None

    bucket = "优化"
    text = s
    m = COMMIT_PREFIX_RE.match(s)
    if m:
        ctype = m.group(1).lower()
        scope = (m.group(2) or "").strip().lower()
        body = m.group(3).strip()
        if ctype in SKIP_TYPES:
            return None
        if scope and any(part.strip() in SKIP_SCOPES for part in re.split(r"[,/]", scope)):
            return None
        if ctype == "feat":
            bucket = "新增"
        elif ctype == "fix":
            bucket = "修复"
        elif ctype in {"perf", "refactor", "enhance", "improve", "ui"}:
            bucket = "优化"
        else:
            return None
        text = body
    else:
        if re.match(r"^(?:ci|build|chore|docs|test|style|release)\b", low):
            return None
        if any(k in s for k in ("修复", "解决", "修正")):
            bucket = "修复"
        elif any(k in s for k in ("新增", "支持", "添加", "上线", "引入")):
            bucket = "新增"

    text = LEADING_VER_RE.sub("", text).strip()
    text = TRAILING_VER_RE.sub("", text).strip()
    text = TRAILING_BUMP_RE.sub("", text).strip()
    if len(text) < 2:
        return None
    return bucket, text


def collect_commits(rev_range: str, paths: list[str], cwd: str | None) -> list[str]:
    cmd = ["log", "--no-merges", "--pretty=format:%s"]
    if rev_range:
        cmd.append(rev_range)
    else:
        cmd.extend(["-n", "20"])
    if paths:
        cmd.append("--")
        cmd.extend(paths)
    return [line.strip() for line in run_git(cmd, cwd).splitlines() if line.strip()]


def generate_notes(
    current_tag: str | None = None,
    prev_tag: str | None = None,
    tag_prefix: str | None = None,
    paths: list[str] | None = None,
    override_file: str | None = None,
    header: str | None = None,
    max_items: int = 12,
    fallback: str = "常规稳定性与构建维护更新",
    cwd: str | None = None,
) -> str:
    if override_file:
        p = pathlib.Path(override_file)
        if p.is_file():
            content = p.read_text(encoding="utf-8").strip()
            if content:
                return content + "\n"

    prev_ref = resolve_prev_ref(prev_tag, current_tag, tag_prefix, cwd)
    rev_range = f"{prev_ref}..HEAD" if prev_ref else ""

    subjects = collect_commits(rev_range, paths or [], cwd)
    if not subjects and paths:
        subjects = collect_commits(rev_range, [], cwd)

    groups: dict[str, list[str]] = {"新增": [], "修复": [], "优化": []}
    seen: set[str] = set()
    total = 0
    overflow = 0

    for subj in subjects:
        parsed = classify_and_clean(subj)
        if not parsed:
            continue
        bucket, text = parsed
        key = text.lower()
        if key in seen:
            continue
        seen.add(key)
        if total < max_items:
            groups[bucket].append(text)
            total += 1
        else:
            overflow += 1

    if total == 0:
        body = f"• {fallback}"
    else:
        sections = [
            "\n".join([f"【{title}】"] + [f"• {item}" for item in groups[title]])
            for title in ("新增", "修复", "优化")
            if groups[title]
        ]
        body = "\n\n".join(sections)
        if overflow > 0:
            body += f"\n\n• 以及其余 {overflow} 项细节优化"

    if header:
        return f"{header}\n\n{body}\n"
    return body + "\n"


def main() -> int:
    parser = argparse.ArgumentParser(description="生成方案 A 统一可读更新日志")
    parser.add_argument("--current-tag", default=None)
    parser.add_argument("--prev-tag", default=None)
    parser.add_argument("--tag-prefix", default=None)
    parser.add_argument("--paths", nargs="*", default=[])
    parser.add_argument("--override", default=None)
    parser.add_argument("--header", default=None)
    parser.add_argument("--max-items", type=int, default=12)
    parser.add_argument("--fallback", default="常规稳定性与构建维护更新")
    parser.add_argument("--cwd", default=None)
    parser.add_argument("--output", default=None)
    args = parser.parse_args()

    notes = generate_notes(
        current_tag=args.current_tag,
        prev_tag=args.prev_tag,
        tag_prefix=args.tag_prefix,
        paths=args.paths,
        override_file=args.override,
        header=args.header,
        max_items=args.max_items,
        fallback=args.fallback,
        cwd=args.cwd,
    )
    if args.output:
        out_path = pathlib.Path(args.output)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(notes, encoding="utf-8")
    else:
        sys.stdout.write(notes)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
