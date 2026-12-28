#!/usr/bin/env python3
"""AC1 Package completeness verifier for ClawHunt #19765."""
import os
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent

REQUIRED_FILES = [
    "README.md",
    "DELIVERY.md",
    ".env.example",
    "docker-compose.yml",
    "Dockerfile",
    "docs/task.md",
    "docs/SOURCES.md",
    "docs/acceptance-checklist-19765.md",
    "workspace/go.mod",
    "workspace/go.sum",
    "workspace/migrations/001_initial_schema.sql",
    "workspace/fixtures/seed_manifest.json",
    "workspace/cmd/class-api/main.go",
    "workspace/cmd/booking-service/main.go",
    "workspace/cmd/waitlist-worker/main.go",
    "reference/SOLUTION.md",
    "reference/go.mod",
    "reference/go.sum",
    "reference/migrations/001_initial_schema.sql",
    "reference/migrations/002_waitlist_and_status.sql",
    "reference/fixtures/seed_manifest.json",
    "reference/cmd/class-api/main.go",
    "reference/cmd/booking-service/main.go",
    "reference/cmd/waitlist-worker/main.go",
    "verifier/verify_package.py",
    "verifier/run_blackbox.py",
    "verifier/run_adversarial.py",
    "verifier/audit_sources.py",
    "scripts/reset.sh",
    "scripts/smoke.sh",
]

REQUIRED_TASK_KEYWORDS = [
    "FIFO",
    "409",
    "2 小时",
    "class-api",
    "booking-service",
    "waitlist-worker",
    "PostgreSQL",
]

REQUIRED_SOURCES_KEYWORDS = [
    "Go 1.22",
    "chi",
    "pgx",
    "postgres:16-alpine",
    "AI",
]


def main() -> int:
    errors = []
    for rel in REQUIRED_FILES:
        p = ROOT / rel
        if not p.exists() or p.stat().st_size == 0:
            errors.append(f"MISSING_OR_EMPTY: {rel}")

    task_path = ROOT / "docs/task.md"
    if task_path.exists():
        text = task_path.read_text(encoding="utf-8")
        for kw in REQUIRED_TASK_KEYWORDS:
            if kw not in text:
                errors.append(f"TASK_MD_MISSING_SECTION_KEYWORD: {kw}")

    sources_path = ROOT / "docs/SOURCES.md"
    if sources_path.exists():
        text = sources_path.read_text(encoding="utf-8")
        for kw in REQUIRED_SOURCES_KEYWORDS:
            if kw not in text:
                errors.append(f"SOURCES_MD_MISSING_KEYWORD: {kw}")

    for mod_rel in ("workspace/go.mod", "reference/go.mod"):
        p = ROOT / mod_rel
        if p.exists():
            txt = p.read_text(encoding="utf-8")
            if "github.com/go-chi/chi/v5" not in txt or "github.com/jackc/pgx/v5" not in txt:
                errors.append(f"GOMOD_MISSING_DEPS: {mod_rel}")

    if errors:
        for e in errors:
            print(f"[FAIL] {e}", file=sys.stderr)
        print("AC1_PACKAGE:FAIL", file=sys.stderr)
        return 1

    print(f"checked_files={len(REQUIRED_FILES)} missing=0")
    print("AC1_PACKAGE:PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
