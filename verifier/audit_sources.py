#!/usr/bin/env python3
"""AC5 Source, License, Secrets, Absolute Path & PII Auditor for ClawHunt #19765."""
import argparse
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

SKIP_DIRS = {".git", "__pycache__", "node_modules", ".cache", "data", "bin"}
SKIP_EXTS = {".png", ".jpg", ".jpeg", ".gif", ".pdf", ".zip", ".tar", ".gz", ".sqlite", ".db"}

SECRET_PATTERNS = [
    ("aws_key", re.compile(r"AKIA[0-9A-Z]{16}")),
    ("github_token", re.compile(r"gh[pousr]_[A-Za-z0-9_]{20,}")),
    ("openai_key", re.compile(r"sk-[A-Za-z0-9]{24,}")),
    ("private_key", re.compile(r"-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----")),
]

ABS_PATH_PATTERNS = [
    ("unix_home", re.compile(r"/home/[a-zA-Z0-9._-]+/")),
    ("macos_users", re.compile(r"/Users/[a-zA-Z0-9._-]+/")),
    ("win_drive", re.compile(r"[A-Za-z]:\\Users\\")),
]

PII_PATTERNS = [
    ("cn_mobile", re.compile(r"(?<!\d)1[3-9]\d{9}(?!\d)")),
    ("email_real", re.compile(r"[a-zA-Z0-9_.+-]+@(gmail|qq|163|outlook|hotmail|yahoo)\.com")),
]


def scan_repo():
    files_scanned = 0
    secrets_hits = []
    abs_path_hits = []
    pii_hits = []

    for path in sorted(ROOT.rglob("*")):
        if not path.is_file():
            continue
        if any(part in SKIP_DIRS for part in path.parts):
            continue
        if path.suffix.lower() in SKIP_EXTS:
            continue
        # Skip self (contains regex patterns)
        if path.resolve() == Path(__file__).resolve():
            continue
        rel = path.relative_to(ROOT).as_posix()
        try:
            text = path.read_text(encoding="utf-8", errors="ignore")
        except Exception:
            continue
        files_scanned += 1

        for name, pat in SECRET_PATTERNS:
            if pat.search(text):
                secrets_hits.append((rel, name))
        for name, pat in ABS_PATH_PATTERNS:
            if pat.search(text):
                abs_path_hits.append((rel, name))
        for name, pat in PII_PATTERNS:
            if pat.search(text):
                pii_hits.append((rel, name))

    return files_scanned, secrets_hits, abs_path_hits, pii_hits


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--out", default="artifacts/source_audit.log")
    args = parser.parse_args()

    sources_doc = ROOT / "docs/SOURCES.md"
    doc_issues = []
    if not sources_doc.exists():
        doc_issues.append("missing docs/SOURCES.md")
    else:
        txt = sources_doc.read_text(encoding="utf-8")
        for req in ("Go 1.22", "github.com/go-chi/chi/v5", "github.com/jackc/pgx/v5", "postgres:16-alpine", "MIT", "AI"):
            if req not in txt:
                doc_issues.append(f"docs/SOURCES.md missing '{req}'")

    files_scanned, secrets_hits, abs_path_hits, pii_hits = scan_repo()

    lines = [
        f"files_scanned={files_scanned}",
        f"secrets={len(secrets_hits)}",
        f"abs_paths={len(abs_path_hits)}",
        f"pii={len(pii_hits)}",
        f"doc_issues={len(doc_issues)}",
    ]
    for h in secrets_hits:
        lines.append(f"SECRET_HIT: {h[0]} ({h[1]})")
    for h in abs_path_hits:
        lines.append(f"ABS_PATH_HIT: {h[0]} ({h[1]})")
    for h in pii_hits:
        lines.append(f"PII_HIT: {h[0]} ({h[1]})")
    for d in doc_issues:
        lines.append(f"DOC_ISSUE: {d}")

    passed = (len(secrets_hits) == 0 and len(abs_path_hits) == 0 and len(pii_hits) == 0 and len(doc_issues) == 0)
    lines.append(f"secrets={len(secrets_hits)} abs_paths={len(abs_path_hits)} pii={len(pii_hits)}")
    lines.append("AC5_SOURCES:PASS" if passed else "AC5_SOURCES:FAIL")

    report_text = "\n".join(lines) + "\n"
    out_path = Path(args.out)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(report_text, encoding="utf-8")
    print(report_text, end="")
    return 0 if passed else 1


if __name__ == "__main__":
    sys.exit(main())
