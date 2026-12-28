#!/usr/bin/env python3
"""AC4 Adversarial & Equivalent Implementation Verifier for ClawHunt #19765.
Verifies:
- 5/5 adversarial mutants are caught (FAIL) by black-box + restart persistence tests
- 2/2 equivalent correct implementations pass (PASS) 100% of black-box + restart persistence tests
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "verifier"))
import run_blackbox  # noqa: E402


def wait_health(base_url: str, timeout: float = 15.0):
    deadline = time.time() + timeout
    last_err = None
    while time.time() < deadline:
        try:
            code, body, _ = run_blackbox.http_json(base_url, "GET", "/healthz", timeout=2.0)
            if code == 200 and body.get("status") == "ok":
                return
        except Exception as e:
            last_err = e
        time.sleep(0.15)
    raise RuntimeError(f"service at {base_url} did not become healthy: {last_err}")


def stop_procs(procs):
    for p in procs:
        if p and p.poll() is None:
            p.terminate()
    for p in procs:
        if p:
            try:
                p.wait(timeout=3)
            except subprocess.TimeoutExpired:
                p.kill()


def check_restart_persistence(start_fn, base_url: str):
    """Books 2 confirmed + 2 waitlisted, restarts the service, cancels 1 confirmed,
    and asserts the 1st waitlisted member survived restart and is promoted FIFO."""
    procs = start_fn()
    try:
        wait_health(base_url)
        run_blackbox.reset_env(base_url)
        ids = []
        for mid in ["MEM-001", "MEM-002", "MEM-003", "MEM-004"]:
            code, body, _ = run_blackbox.http_json(base_url, "POST", "/api/v1/bookings", {"class_id": "CLS-YOGA-01", "member_id": mid})
            assert code == 201, f"book {mid} failed: {code} {body}"
            ids.append(body)
        assert ids[0]["status"] == "CONFIRMED" and ids[2]["status"] == "WAITLISTED"
    finally:
        stop_procs(procs)

    # Restart process against the same persistent storage
    procs2 = start_fn()
    try:
        wait_health(base_url)
        code, cancel_res, _ = run_blackbox.http_json(base_url, "POST", f"/api/v1/bookings/{ids[0]['id']}/cancel", {})
        assert code == 200, f"cancel after restart failed: {code} {cancel_res}"
        assert cancel_res.get("promoted_member_id") == "MEM-003", (
            f"waitlist lost on restart! expected promoted_member_id=MEM-003, got {cancel_res}"
        )
    finally:
        stop_procs(procs2)


def run_sqlite_case(name: str, port: int, mutant: str, expect_pass: bool, tmpdir: Path):
    db_path = str(tmpdir / f"{name}.sqlite")
    base_url = f"http://127.0.0.1:{port}"

    def start_fn():
        p = subprocess.Popen(
            [
                sys.executable,
                str(ROOT / "verifier/equiv_sqlite_server.py"),
                "--port",
                str(port),
                "--db",
                db_path,
                "--mutant",
                mutant,
            ],
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
        )
        return [p]

    failed_reasons = []
    procs = start_fn()
    try:
        wait_health(base_url)
        bb = run_blackbox.run_suite(base_url, p95_limit_ms=250.0)
        if bb["verdict"] != "PASS":
            failed_reasons.extend(c["name"] for c in bb["checks"] if c["status"] != "PASS")
    finally:
        stop_procs(procs)

    try:
        check_restart_persistence(start_fn, base_url)
    except Exception as exc:
        failed_reasons.append(f"restart_persistence:{exc}")

    actual_pass = len(failed_reasons) == 0
    ok = actual_pass == expect_pass
    return {
        "name": name,
        "kind": "equivalent" if expect_pass else "adversarial",
        "expected": "PASS" if expect_pass else "FAIL",
        "actual": "PASS" if actual_pass else "FAIL",
        "ok": ok,
        "failed_checks": failed_reasons,
    }


def run_go_custom_cutoff_case(tmpdir: Path):
    """Equivalent implementation #2: Go reference microservices on alternate ports with cutoff=90m & seed=20261."""
    go_bin = os.environ.get("GO_BIN") or shutil.which("go")
    if not go_bin:
        raise RuntimeError("go binary not found in PATH or GO_BIN")

    bin_dir = tmpdir / "go-bins"
    bin_dir.mkdir(parents=True, exist_ok=True)
    for svc in ("booking-service", "waitlist-worker", "class-api"):
        subprocess.run(
            [go_bin, "build", "-o", str(bin_dir / svc), f"./cmd/{svc}"],
            cwd=str(ROOT / "reference"),
            check=True,
        )

    data_file = str(tmpdir / "go_equiv_state.json")
    env = os.environ.copy()
    env.update(
        {
            "STORAGE_BACKEND": "file",
            "DATA_FILE": data_file,
            "CLASS_API_ADDR": ":18080",
            "BOOKING_SERVICE_ADDR": ":18081",
            "WAITLIST_WORKER_ADDR": ":18082",
            "BOOKING_SERVICE_URL": "http://127.0.0.1:18081",
            "WAITLIST_WORKER_URL": "http://127.0.0.1:18082",
            "CANCEL_CUTOFF_MINUTES": "90",
            "SEED": "20261",
            "ENABLE_TEST_CLOCK": "true",
        }
    )
    base_url = "http://127.0.0.1:18080"

    def start_fn():
        p1 = subprocess.Popen([str(bin_dir / "booking-service")], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        p2 = subprocess.Popen([str(bin_dir / "waitlist-worker")], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        p3 = subprocess.Popen([str(bin_dir / "class-api")], env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        return [p1, p2, p3]

    failed_reasons = []
    procs = start_fn()
    try:
        wait_health(base_url)
        bb = run_blackbox.run_suite(base_url, p95_limit_ms=150.0)
        if bb["verdict"] != "PASS":
            failed_reasons.extend(c["name"] for c in bb["checks"] if c["status"] != "PASS")
    finally:
        stop_procs(procs)

    try:
        check_restart_persistence(start_fn, base_url)
    except Exception as exc:
        failed_reasons.append(f"restart_persistence:{exc}")

    actual_pass = len(failed_reasons) == 0
    return {
        "name": "equiv_go_custom_cutoff_90m_port_18080",
        "kind": "equivalent",
        "expected": "PASS",
        "actual": "PASS" if actual_pass else "FAIL",
        "ok": actual_pass,
        "failed_checks": failed_reasons,
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--report", default="artifacts/adversarial_report.json")
    args = parser.parse_args()

    adv_specs = [
        ("adv_cancel_no_release", 18091, "cancel_no_release"),
        ("adv_inmemory_waitlist_lost_on_restart", 18092, "inmemory_waitlist"),
        ("adv_no_overlap_check", 18093, "no_overlap_check"),
        ("adv_over_capacity_promotion", 18094, "over_capacity"),
        ("adv_missing_cutoff_lock", 18095, "missing_cutoff_lock"),
    ]

    results = []
    with tempfile.TemporaryDirectory(prefix="clawhunt_19765_adv_") as td:
        tmpdir = Path(td)
        for name, port, mutant in adv_specs:
            res = run_sqlite_case(name, port, mutant, expect_pass=False, tmpdir=tmpdir)
            results.append(res)
            print(f"[ADV] {res['name']}: expected={res['expected']} actual={res['actual']} ok={res['ok']} caught={res['failed_checks']}")

        eq1 = run_sqlite_case("equiv_alt_python_sqlite_impl", 18096, "none", expect_pass=True, tmpdir=tmpdir)
        results.append(eq1)
        print(f"[EQUIV] {eq1['name']}: expected={eq1['expected']} actual={eq1['actual']} ok={eq1['ok']}")

        eq2 = run_go_custom_cutoff_case(tmpdir)
        results.append(eq2)
        print(f"[EQUIV] {eq2['name']}: expected={eq2['expected']} actual={eq2['actual']} ok={eq2['ok']}")

    adv_caught = sum(1 for r in results if r["kind"] == "adversarial" and r["ok"])
    adv_total = sum(1 for r in results if r["kind"] == "adversarial")
    eq_pass = sum(1 for r in results if r["kind"] == "equivalent" and r["ok"])
    eq_total = sum(1 for r in results if r["kind"] == "equivalent")

    report = {
        "adversarial_caught": adv_caught,
        "adversarial_total": adv_total,
        "equivalent_pass": eq_pass,
        "equivalent_total": eq_total,
        "verdict": "PASS" if (adv_caught == adv_total and eq_pass == eq_total) else "FAIL",
        "cases": results,
    }
    out_path = Path(args.report)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    summary = f"ADVERSARIAL_CAUGHT:{adv_caught}/{adv_total} EQUIVALENT_PASS:{eq_pass}/{eq_total}"
    print(summary)
    return 0 if report["verdict"] == "PASS" else 1


if __name__ == "__main__":
    sys.exit(main())
