#!/usr/bin/env python3
"""AC3 Independent Black-Box Verifier for ClawHunt #19765.
Does NOT import any Go/reference business code; interacts strictly via external HTTP contract.
"""
import argparse
import concurrent.futures
import datetime as dt
import json
import math
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path


def http_json(base_url: str, method: str, path: str, body=None, headers=None, timeout=10.0):
    url = base_url.rstrip("/") + path
    data = None
    req_headers = {"Accept": "application/json"}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        req_headers["Content-Type"] = "application/json"
    if headers:
        req_headers.update(headers)
    req = urllib.request.Request(url, data=data, headers=req_headers, method=method)
    t0 = time.perf_counter()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8")
            elapsed_ms = (time.perf_counter() - t0) * 1000.0
            return resp.status, json.loads(raw) if raw else {}, elapsed_ms
    except urllib.error.HTTPError as e:
        raw = e.read().decode("utf-8")
        elapsed_ms = (time.perf_counter() - t0) * 1000.0
        try:
            payload = json.loads(raw) if raw else {}
        except Exception:
            payload = {"raw": raw}
        return e.code, payload, elapsed_ms


def parse_rfc3339(ts: str) -> dt.datetime:
    return dt.datetime.fromisoformat(ts.replace("Z", "+00:00"))


def fmt_rfc3339(t: dt.datetime) -> str:
    return t.astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def reset_env(base_url: str):
    code, body, _ = http_json(base_url, "POST", "/internal/reset", {})
    if code != 200:
        raise RuntimeError(f"reset failed: status={code} body={body}")


def run_suite(base_url: str, p95_limit_ms: float = 150.0) -> dict:
    checks = []
    samples = {}

    def record(name: str, fn):
        try:
            detail = fn()
            checks.append({"name": name, "status": "PASS", "detail": detail})
            print(f"[PASS] {name}: {detail}")
        except Exception as exc:
            checks.append({"name": name, "status": "FAIL", "error": str(exc)})
            print(f"[FAIL] {name}: {exc}")

    # 1. Health check & dynamic cutoff discovery
    cutoff_minutes = 120

    def check_healthz():
        nonlocal cutoff_minutes
        code, body, ms = http_json(base_url, "GET", "/healthz")
        assert code == 200, f"expected 200, got {code}: {body}"
        assert body.get("status") == "ok", f"status not ok: {body}"
        for k, v in body.get("dependencies", {}).items():
            assert v == "ok", f"dependency {k} is {v}"
        if isinstance(body.get("cutoff_minutes"), int) and body["cutoff_minutes"] > 0:
            cutoff_minutes = body["cutoff_minutes"]
        samples["healthz"] = {"status": code, "body": body, "latency_ms": round(ms, 2)}
        return f"status=ok cutoff_minutes={cutoff_minutes} latency_ms={ms:.1f}"

    record("healthz_ok", check_healthz)

    # 2. Legacy class schedule & member card query regression
    def check_legacy_regression():
        reset_env(base_url)
        c1, b1, _ = http_json(base_url, "GET", "/api/v1/classes")
        assert c1 == 200 and len(b1.get("classes", [])) >= 6, f"classes={c1} {b1}"
        c2, b2, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-YOGA-01")
        assert c2 == 200 and b2.get("capacity") == 2, f"class detail={c2} {b2}"
        c3, b3, _ = http_json(base_url, "GET", "/api/v1/members/MEM-001/cards")
        assert c3 == 200 and b3["cards"][0]["remaining_credits"] == 10, f"cards={c3} {b3}"
        c4, _, _ = http_json(base_url, "GET", "/api/v1/members/MEM-UNKNOWN/cards")
        assert c4 == 404, f"unknown member expected 404, got {c4}"
        samples["legacy_cards"] = {"status": c3, "body": b3}
        return f"classes={len(b1['classes'])} mem001_credits=10 unknown_404=ok"

    record("legacy_schedule_and_cards_regression", check_legacy_regression)

    # 3. Waitlist FIFO ordering, atomic cancel+promotion, capacity invariant & credit accounting
    def check_waitlist_fifo():
        reset_env(base_url)
        # CLS-YOGA-01 has capacity 2
        created = []
        for mid in ["MEM-001", "MEM-002", "MEM-003", "MEM-004", "MEM-005"]:
            code, body, _ = http_json(base_url, "POST", "/api/v1/bookings", {"class_id": "CLS-YOGA-01", "member_id": mid})
            assert code == 201, f"{mid} book expected 201, got {code}: {body}"
            created.append(body)

        assert created[0]["status"] == "CONFIRMED" and created[1]["status"] == "CONFIRMED"
        assert all(b["status"] == "WAITLISTED" for b in created[2:]), f"expected WAITLISTED: {created[2:]}"
        positions = [b["waitlist_position"] for b in created[2:]]
        assert positions == sorted(positions) and len(set(positions)) == 3, f"non-monotonic FIFO positions: {positions}"

        # Waitlisted member credit must NOT be deducted yet
        _, c3_before, _ = http_json(base_url, "GET", "/api/v1/members/MEM-003/cards")
        assert c3_before["cards"][0]["remaining_credits"] == 10, f"waitlisted member credit deducted early: {c3_before}"

        # Check class summary invariant: confirmed <= capacity
        _, cls_full, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-YOGA-01")
        assert cls_full["confirmed_count"] == 2 and cls_full["waitlist_count"] == 3 and cls_full["available_seats"] == 0, cls_full

        # Cancel MEM-001 -> MEM-003 MUST be promoted first (strict FIFO)
        code, cancel1, _ = http_json(base_url, "POST", f"/api/v1/bookings/{created[0]['id']}/cancel", {})
        assert code == 200, f"cancel1 expected 200, got {code}: {cancel1}"
        assert cancel1["booking"]["status"] == "CANCELLED"
        assert cancel1["credit_refunded"] == 1 and cancel1["penalty_applied"] is False
        assert cancel1.get("promoted_booking_id") == created[2]["id"], f"expected MEM-003 promoted, got {cancel1}"
        assert cancel1.get("promoted_member_id") == "MEM-003", f"expected MEM-003 promoted, got {cancel1}"

        # Verify credits: MEM-001 refunded (10), MEM-003 deducted (9)
        _, c1_after, _ = http_json(base_url, "GET", "/api/v1/members/MEM-001/cards")
        _, c3_after, _ = http_json(base_url, "GET", "/api/v1/members/MEM-003/cards")
        assert c1_after["cards"][0]["remaining_credits"] == 10, f"MEM-001 not refunded: {c1_after}"
        assert c3_after["cards"][0]["remaining_credits"] == 9, f"MEM-003 not charged on promotion: {c3_after}"

        # Verify class invariant still holds: confirmed == 2 (never > capacity), waitlist == 2
        _, cls_after1, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-YOGA-01")
        assert cls_after1["confirmed_count"] == 2 and cls_after1["waitlist_count"] == 2, cls_after1

        # Cancel MEM-002 -> MEM-004 MUST be promoted second (strict FIFO)
        code, cancel2, _ = http_json(base_url, "POST", f"/api/v1/bookings/{created[1]['id']}/cancel", {})
        assert code == 200 and cancel2.get("promoted_member_id") == "MEM-004", f"expected MEM-004 promoted, got {cancel2}"

        _, wl_after, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-YOGA-01/waitlist")
        remaining_wl = [e["member_id"] for e in wl_after.get("waitlist", [])]
        assert remaining_wl == ["MEM-005"], f"expected remaining waitlist [MEM-005], got {remaining_wl}"
        samples["cancel_and_promote"] = {"status": code, "body": cancel1}
        return "fifo_order=[MEM-003->MEM-004] remaining=[MEM-005] capacity_invariant=ok"

    record("waitlist_fifo_and_promotion", check_waitlist_fifo)

    # 4. Overlapping time-slot conflict (409) & adjacent slot allowed (201)
    def check_overlap_conflict():
        reset_env(base_url)
        c1, b1, _ = http_json(base_url, "POST", "/api/v1/bookings", {"class_id": "CLS-YOGA-01", "member_id": "MEM-006"})
        assert c1 == 201 and b1["status"] == "CONFIRMED"

        # CLS-OVERLAP-01 overlaps CLS-YOGA-01 by 30 minutes -> MUST be 409
        c2, b2, _ = http_json(base_url, "POST", "/api/v1/bookings", {"class_id": "CLS-OVERLAP-01", "member_id": "MEM-006"})
        assert c2 == 409, f"expected 409 on overlapping class, got {c2}: {b2}"

        # CLS-ADJACENT-01 starts exactly when CLS-YOGA-01 ends -> MUST be 201
        c3, b3, _ = http_json(base_url, "POST", "/api/v1/bookings", {"class_id": "CLS-ADJACENT-01", "member_id": "MEM-006"})
        assert c3 == 201 and b3["status"] == "CONFIRMED", f"expected 201 on adjacent class, got {c3}: {b3}"
        samples["overlap_409"] = {"status": c2, "body": b2}
        return "overlap_status=409 adjacent_status=201"

    record("overlap_conflict_409_and_adjacent_ok", check_overlap_conflict)

    # 5. Cutoff window exact boundary precision & late-cancel card credit deduction
    def check_cutoff_boundary():
        reset_env(base_url)
        _, cls, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-BOUNDARY-01")
        start_time = parse_rfc3339(cls["start_time"])

        _, b1, _ = http_json(base_url, "POST", "/api/v1/bookings", {"class_id": cls["id"], "member_id": "MEM-007"})
        _, b2, _ = http_json(base_url, "POST", "/api/v1/bookings", {"class_id": cls["id"], "member_id": "MEM-008"})

        # Exact boundary: start_time - cutoff_minutes -> free cancel allowed (200, refund=1)
        exact_ts = fmt_rfc3339(start_time - dt.timedelta(minutes=cutoff_minutes))
        c_exact, r_exact, _ = http_json(base_url, "POST", f"/api/v1/bookings/{b1['id']}/cancel", {}, headers={"X-Test-Now": exact_ts})
        assert c_exact == 200 and r_exact["booking"]["status"] == "CANCELLED" and r_exact["credit_refunded"] == 1, f"exact boundary failed: {c_exact} {r_exact}"

        # 1 second inside cutoff: start_time - cutoff_minutes + 1s -> locked (409)
        inside_ts = fmt_rfc3339(start_time - dt.timedelta(minutes=cutoff_minutes) + dt.timedelta(seconds=1))
        c_lock, r_lock, _ = http_json(base_url, "POST", f"/api/v1/bookings/{b2['id']}/cancel", {}, headers={"X-Test-Now": inside_ts})
        assert c_lock == 409, f"1s inside cutoff expected 409 lock, got {c_lock}: {r_lock}"

        # Force penalty inside cutoff -> 200 LATE_CANCELLED, credit_refunded=0, remaining_credits stays 9
        c_pen, r_pen, _ = http_json(base_url, "POST", f"/api/v1/bookings/{b2['id']}/cancel", {"force_penalty": True}, headers={"X-Test-Now": inside_ts})
        assert c_pen == 200 and r_pen["booking"]["status"] == "LATE_CANCELLED" and r_pen["penalty_applied"] is True and r_pen["credit_refunded"] == 0, f"late cancel failed: {c_pen} {r_pen}"

        _, cards_after, _ = http_json(base_url, "GET", "/api/v1/members/MEM-008/cards")
        assert cards_after["cards"][0]["remaining_credits"] == 9, f"expected 1 credit deducted (9 left), got {cards_after}"
        samples["cutoff_locked_409"] = {"status": c_lock, "body": r_lock}
        samples["late_cancel_penalty"] = {"status": c_pen, "body": r_pen}
        return f"cutoff={cutoff_minutes}m exact_boundary=200 inside_1s=409 force_penalty=LATE_CANCELLED(credits=9)"

    record("cutoff_window_exact_boundary", check_cutoff_boundary)

    # 6. Concurrency: 30 concurrent members racing for last 3 seats (exact 3 CONFIRMED, 27 WAITLISTED, p95 < 150ms)
    def check_concurrency_30_for_3():
        reset_env(base_url)

        def book_one(idx: int):
            mid = f"MEM-{idx:03d}"
            return http_json(base_url, "POST", "/api/v1/bookings", {"class_id": "CLS-RACE-01", "member_id": mid})

        with concurrent.futures.ThreadPoolExecutor(max_workers=30) as pool:
            futs = [pool.submit(book_one, i) for i in range(11, 41)]
            results = [f.result() for f in futs]

        latencies = sorted(r[2] for r in results)
        p95_idx = max(0, math.ceil(0.95 * len(latencies)) - 1)
        p95_ms = latencies[p95_idx]

        statuses = [r[0] for r in results]
        assert all(s == 201 for s in statuses), f"expected all 30 requests 201, got statuses={set(statuses)}"

        confirmed = [r[1] for r in results if r[1].get("status") == "CONFIRMED"]
        waitlisted = [r[1] for r in results if r[1].get("status") == "WAITLISTED"]
        assert len(confirmed) == 3, f"expected exact 3 CONFIRMED, got {len(confirmed)}"
        assert len(waitlisted) == 27, f"expected exact 27 WAITLISTED, got {len(waitlisted)}"

        _, cls_after, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-RACE-01")
        assert cls_after["confirmed_count"] == 3 and cls_after["waitlist_count"] == 27 and cls_after["available_seats"] == 0, cls_after

        # Verify p95 latency SLA
        assert p95_ms < p95_limit_ms, f"p95 latency {p95_ms:.2f}ms exceeded {p95_limit_ms}ms"

        # Cancel 1 confirmed booking and verify exact #1 FIFO waitlisted member is promoted
        first_wl = min(waitlisted, key=lambda b: b["waitlist_position"])
        c_can, r_can, _ = http_json(base_url, "POST", f"/api/v1/bookings/{confirmed[0]['id']}/cancel", {})
        assert c_can == 200 and r_can.get("promoted_booking_id") == first_wl["id"], f"expected first FIFO {first_wl['id']} promoted, got {r_can}"

        _, cls_post_promote, _ = http_json(base_url, "GET", "/api/v1/classes/CLS-RACE-01")
        assert cls_post_promote["confirmed_count"] == 3 and cls_post_promote["waitlist_count"] == 26, cls_post_promote

        samples["concurrency_summary"] = {
            "total_requests": 30,
            "confirmed": len(confirmed),
            "waitlisted": len(waitlisted),
            "p95_ms": round(p95_ms, 2),
            "max_ms": round(latencies[-1], 2),
        }
        return f"confirmed=3 waitlisted=27 p95={p95_ms:.2f}ms (<{p95_limit_ms}ms) fifo_promote=ok"

    record("concurrency_30_for_3_seats_and_p95", check_concurrency_30_for_3)

    passed = sum(1 for c in checks if c["status"] == "PASS")
    failed = len(checks) - passed
    return {
        "base_url": base_url,
        "total": len(checks),
        "passed": passed,
        "failed": failed,
        "verdict": "PASS" if failed == 0 else "FAIL",
        "checks": checks,
        "samples": samples,
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base-url", default="http://127.0.0.1:8080")
    parser.add_argument("--report", default="artifacts/verifier_report.json")
    parser.add_argument("--p95-limit-ms", type=float, default=150.0)
    args = parser.parse_args()

    report = run_suite(args.base_url, p95_limit_ms=args.p95_limit_ms)
    out_path = Path(args.report)
    out_path.parent.mkdir(parents=True, exist_ok=True)
    out_path.write_text(json.dumps(report, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")

    if report["verdict"] == "PASS":
        print(f"BLACKBOX:PASS ({report['passed']}/{report['total']})")
        return 0
    print(f"BLACKBOX:FAIL ({report['passed']}/{report['total']})", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
