#!/usr/bin/env python3
"""Extract user-facing dashboard strings and compare them with the i18n
manifest (G43).

The dashboard is the single-file app web/index.html. "User-facing string"
is defined deterministically here as the static text of:

  * nav-item button labels (`<button ... data-view="...">LABEL</button>`),
  * headings h1-h4,
  * table headers (th),
  * option labels,
  * button labels,
  * aria-label attributes.

Only literal text in the served HTML is extracted; nothing is invented and
no string is translated. The manifest records today's set so a NEW
user-facing string (added later without a manifest entry) fails the gate.

Usage:
  i18n_strings.py extract <index.html>                 JSON list to stdout
  i18n_strings.py write  <manifest.json> <strings.json> write the manifest
  i18n_strings.py check  <manifest.json> <strings.json> list untracked, exit 1
"""

import html
import json
import os
import re
import sys


def strip_tags(raw: str) -> str:
    text = re.sub(r"<[^>]+>", " ", raw)
    text = html.unescape(text)
    return re.sub(r"\s+", " ", text).strip()


def keep(s: str) -> bool:
    if len(s) < 2 or len(s) > 120:
        return False
    if not re.search(r"[A-Za-z]", s):
        return False
    # Reject anything that smells like embedded code rather than a label.
    code_markers = ("{", "}", "<", ">", "&&", "||", "=>", "'", '"', "`", "\\", "$")
    if any(m in s for m in code_markers):
        return False
    return True


def extract(path: str) -> list:
    with open(path, "r", encoding="utf-8") as f:
        doc = f.read()
    # Only static markup is in scope: drop every <script> and <style> block
    # first, so string literals and template code inside the app's JS are
    # never mistaken for a user-facing label.
    doc = re.sub(r"<script\b.*?</script>", " ", doc, flags=re.S | re.I)
    doc = re.sub(r"<style\b.*?</style>", " ", doc, flags=re.S | re.I)
    found = set()
    patterns = [
        r'<button[^>]*data-view="[^"]*"[^>]*>(.*?)</button>',
        r"<h[1-4][^>]*>(.*?)</h[1-4]>",
        r"<th[^>]*>(.*?)</th>",
        r"<option[^>]*>(.*?)</option>",
        r"<button[^>]*>(.*?)</button>",
    ]
    flags = re.S | re.I
    for pat in patterns:
        for m in re.finditer(pat, doc, flags):
            s = strip_tags(m.group(1))
            if keep(s):
                found.add(s)
    for m in re.finditer(r'aria-label="([^"]+)"', doc, re.I):
        s = html.unescape(m.group(1)).strip()
        if keep(s):
            found.add(s)
    return sorted(found)


def main(argv: list) -> int:
    if len(argv) < 3:
        print(__doc__, file=sys.stderr)
        return 2
    cmd = argv[1]
    if cmd == "extract":
        json.dump({"strings": extract(argv[2])}, sys.stdout)
        sys.stdout.write("\n")
        return 0
    if cmd == "write":
        manifest, strings_path = argv[2], argv[3]
        strings = json.load(open(strings_path, encoding="utf-8"))["strings"]
        doc = {
            "schema": 1,
            "source": "web/index.html",
            "extractor": "scripts/i18n_strings.py extract (nav labels, headings, table headers, option labels, button labels, aria-label)",
            "note": "Static user-facing strings currently shipped in the dashboard. A new string must be added here (bash scripts/check-i18n.sh --update) when it is introduced.",
            "strings": strings,
        }
        parent = os.path.dirname(manifest)
        if parent:
            os.makedirs(parent, exist_ok=True)
        # newline="\n" keeps the manifest byte-identical on Linux and
        # Windows (the index stores it LF); the default would emit CRLF on
        # Windows and make the gate see phantom drift on the other OS.
        with open(manifest, "w", encoding="utf-8", newline="\n") as f:
            json.dump(doc, f, indent=2, ensure_ascii=False)
            f.write("\n")
        print(f"i18n: manifest written: {manifest} ({len(strings)} strings)")
        return 0
    if cmd == "check":
        manifest, strings_path = argv[2], argv[3]
        known = set(json.load(open(manifest, encoding="utf-8"))["strings"])
        now = set(json.load(open(strings_path, encoding="utf-8"))["strings"])
        untracked = sorted(now - known)
        for s in untracked:
            print(f"i18n: untracked user-facing string: {s!r}", file=sys.stderr)
        print(f"i18n: {len(now)} strings extracted, {len(untracked)} untracked (not in the manifest)")
        return 1 if untracked else 0
    print(f"i18n_strings.py: unknown command {cmd!r}", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
