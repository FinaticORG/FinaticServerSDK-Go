#!/usr/bin/env python3
"""Print the CHANGELOG.md entry for one version (release notes). Exit 1 if absent.

Usage: scripts/changelog_entry.py 0.2.0
"""
import re
import sys
from pathlib import Path

version = sys.argv[1].lstrip("v")
text = Path(sys.argv[2] if len(sys.argv) > 2 else "CHANGELOG.md").read_text(encoding="utf-8")
match = re.search(rf"^## \[?{re.escape(version)}\]?[^\n]*\n(.*?)(?=^## |\Z)", text, re.M | re.S)
if not match or not match.group(1).strip():
    sys.exit(f"CHANGELOG.md has no entry for {version}; run the Prepare release workflow first")
print(match.group(1).strip())
