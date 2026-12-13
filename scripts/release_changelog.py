#!/usr/bin/env python3
"""Write the CHANGELOG.md entry for a release from conventional commits.

Usage (release workflow):

    python scripts/release_changelog.py --version 1.0.12

The entry covers ``git log --no-merges <base>..HEAD`` where ``<base>`` is the
merge-base of HEAD and the newest earlier ``vX.Y.Z`` tag (release tags sit on
bump commits off ``main``, so they are not always ancestors). Squashed
promote/sync commits are expanded from the ``* type(scope): subject`` lines in
their bodies. A hand-written ``## Unreleased`` section at the top of the
changelog is folded into the entry under "Notes" and removed.

Stdlib only.
"""

from __future__ import annotations

import argparse
import re
import subprocess
import sys
from dataclasses import dataclass
from pathlib import Path

HEADER = "# Changelog\n\n"
CONVENTIONAL = re.compile(
    r"^(?P<type>[a-zA-Z]+)(?:\((?P<scope>[^)]*)\))?(?P<bang>!)?:\s*(?P<subject>.+)$"
)
BODY_BULLET = re.compile(r"^\s*[*-]\s+(?P<line>[a-zA-Z]+(?:\([^)]*\))?!?:\s*.+)$")
TAG = re.compile(r"^v?(\d+)\.(\d+)\.(\d+)$")
SECTIONS = (
    ("breaking", "Breaking changes"),
    ("feat", "Features"),
    ("fix", "Fixes"),
    ("perf", "Performance"),
    ("other", "Other changes"),
)
SKIP_SUBJECT = re.compile(
    r"^(chore\(release\)|Merge |merge |chore: sync |chore\(sync\))", re.IGNORECASE
)


@dataclass(frozen=True)
class Change:
    section: str
    text: str


def classify(subject: str, body: str = "") -> Change | None:
    """Map one conventional commit subject to a changelog line, or None."""
    match = CONVENTIONAL.match(subject.strip())
    if not match:
        return Change("other", subject.strip()) if subject.strip() else None
    kind = match.group("type").lower()
    scope = (match.group("scope") or "").strip()
    text = match.group("subject").strip()
    if scope:
        text = f"**{scope}:** {text}"
    if match.group("bang") or "BREAKING CHANGE" in body:
        return Change("breaking", text)
    if kind in ("feat", "fix", "perf"):
        return Change(kind, text)
    return Change("other", text)


def changes_from_commits(commits: list[tuple[str, str]]) -> list[Change]:
    """Classify (subject, body) pairs; expand squashed promote/sync bodies."""
    seen: set[str] = set()
    out: list[Change] = []

    def add(change: Change | None) -> None:
        if change is None:
            return
        key = _key(change.text)
        if key in seen:
            return
        seen.add(key)
        out.append(change)

    for subject, body in commits:
        if SKIP_SUBJECT.match(subject.strip()):
            for line in body.splitlines():
                bullet = BODY_BULLET.match(line)
                if bullet and not SKIP_SUBJECT.match(bullet.group("line")):
                    add(classify(bullet.group("line")))
            continue
        add(classify(subject, body))
    return out


def _key(text: str) -> str:
    return re.sub(r"\s*\(#\d+\)", "", text).replace("**", "").strip().lower()


def drop_already_released(changes: list[Change], changelog: str) -> list[Change]:
    """Skip lines an earlier entry already lists (develop/main history overlap)."""
    released = {
        _key(line[2:]) for line in changelog.splitlines() if line.startswith("- ")
    }
    return [c for c in changes if _key(c.text) not in released]


def render_entry(version: str, changes: list[Change], notes: list[str]) -> str:
    lines = [f"## {version}", ""]
    for key, title in SECTIONS:
        items = [c.text for c in changes if c.section == key]
        if items:
            lines += [f"### {title}", "", *[f"- {item}" for item in items], ""]
    if notes:
        lines += ["### Notes", "", *notes, ""]
    if len(lines) == 2:
        lines += ["- No user-facing changes.", ""]
    return "\n".join(lines) + "\n"


def split_unreleased(text: str) -> tuple[list[str], str]:
    """Pop a leading ``## Unreleased...`` section; return (its lines, rest)."""
    body = text[len(HEADER) :] if text.startswith(HEADER) else text.lstrip()
    if body.startswith("# Changelog"):
        body = body.split("\n", 1)[1].lstrip("\n") if "\n" in body else ""
    if not body.lower().startswith("## unreleased"):
        return [], body
    _, _, remainder = body.partition("\n")
    match = re.search(r"^## ", remainder, flags=re.MULTILINE)
    section = remainder[: match.start()] if match else remainder
    rest = remainder[match.start() :] if match else ""
    notes = [line.rstrip() for line in section.strip("\n").splitlines()]
    return notes, rest


def insert_entry(text: str, version: str, changes: list[Change]) -> str:
    if re.search(rf"^## {re.escape(version)}\s*$", text, flags=re.MULTILINE):
        return text
    notes, rest = split_unreleased(text)
    return HEADER + render_entry(version, changes, notes) + rest


def extract_entry(text: str, version: str) -> str | None:
    """Return the ``## <version>`` section of a changelog, heading included."""
    match = re.search(rf"^## {re.escape(version)}\s*$", text, flags=re.MULTILINE)
    if not match:
        return None
    following = re.search(r"^## ", text[match.end() :], flags=re.MULTILINE)
    end = match.end() + following.start() if following else len(text)
    return text[match.start() : end].rstrip("\n") + "\n\n"


def _bullet_blocks(lines: list[str]) -> list[list[str]]:
    blocks: list[list[str]] = []
    for line in lines:
        if line.startswith(("- ", "* ")) or not blocks:
            blocks.append([line])
        elif line.startswith((" ", "\t")) and line.strip():
            blocks[-1].append(line)
        else:
            blocks.append([line])
    return blocks


def _squash(text: str) -> str:
    return " ".join(_key(text).split())


def sync_entry(target: str, source: str, version: str) -> str:
    """Copy a released entry from ``source`` (main) into ``target`` (develop).

    The release bump runs on main; develop gets the same version entry so the
    next release starts from the right place. Bullets of develop's leading
    ``## Unreleased`` section that the released entry already lists are
    dropped (their text was folded into the entry); the rest stay unreleased.
    """
    if extract_entry(target, version) is not None:
        return target
    entry = extract_entry(source, version)
    if entry is None:
        raise ValueError(f"source changelog has no ## {version} entry")
    body = target[len(HEADER) :] if target.startswith(HEADER) else target.lstrip()
    if body.startswith("# Changelog"):
        body = body.split("\n", 1)[1].lstrip("\n") if "\n" in body else ""
    unreleased = ""
    if body.lower().startswith("## unreleased"):
        heading, _, remainder = body.partition("\n")
        match = re.search(r"^## ", remainder, flags=re.MULTILINE)
        section = remainder[: match.start()] if match else remainder
        body = remainder[match.start() :] if match else ""
        released = _squash(entry)
        kept = [
            block
            for block in _bullet_blocks(section.strip("\n").splitlines())
            if not (
                block[0].startswith(("- ", "* "))
                and _squash(" ".join(line.strip() for line in block)[2:]) in released
            )
        ]
        lines = [line for block in kept for line in block]
        if any(line.startswith(("- ", "* ")) for line in lines):
            text = "\n".join(lines).strip("\n")
            text = re.sub(r"\n{3,}", "\n\n", text)
            unreleased = f"{heading}\n\n{text}\n\n"
    return HEADER + unreleased + entry + body


def _git(*args: str, cwd: Path | None = None) -> str:
    return subprocess.run(
        ["git", *args], cwd=cwd, check=True, capture_output=True, text=True
    ).stdout


def previous_tag(version: str, cwd: Path | None = None) -> str | None:
    wanted = tuple(int(p) for p in version.split("."))
    tags = []
    for tag in _git("tag", "--list", cwd=cwd).split():
        match = TAG.match(tag)
        if match:
            parts = tuple(int(p) for p in match.groups())
            if parts < wanted:
                tags.append((parts, tag))
    return max(tags)[1] if tags else None


def commits_since(base: str | None, rev: str, cwd: Path | None = None):
    span = rev
    if base:
        merge_base = _git("merge-base", base, rev, cwd=cwd).strip()
        span = f"{merge_base}..{rev}"
    raw = _git("log", "--no-merges", "--format=%s%x1f%b%x1e", span, cwd=cwd)
    commits = []
    for record in raw.split("\x1e"):
        if record.strip():
            subject, _, body = record.strip("\n").partition("\x1f")
            commits.append((subject, body))
    return commits


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--version", required=True)
    parser.add_argument("--changelog", default="CHANGELOG.md")
    parser.add_argument("--rev", default="HEAD")
    parser.add_argument("--prev-tag", help="override the previous release tag")
    parser.add_argument("--print", action="store_true", help="print, do not write")
    parser.add_argument(
        "--sync-from",
        metavar="CHANGELOG",
        help="copy the released --version entry from this changelog (main) "
        "instead of building one from git log",
    )
    args = parser.parse_args(argv)

    if args.sync_from:
        path = Path(args.changelog)
        existing = path.read_text(encoding="utf-8") if path.exists() else HEADER
        source = Path(args.sync_from).read_text(encoding="utf-8")
        path.write_text(sync_entry(existing, source, args.version), encoding="utf-8")
        return 0

    base = args.prev_tag or previous_tag(args.version)
    path = Path(args.changelog)
    existing = path.read_text(encoding="utf-8") if path.exists() else HEADER
    changes = drop_already_released(
        changes_from_commits(commits_since(base, args.rev)), existing
    )
    if args.print:
        sys.stdout.write(render_entry(args.version, changes, []))
        return 0
    path.write_text(insert_entry(existing, args.version, changes), encoding="utf-8")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
