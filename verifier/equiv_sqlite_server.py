#!/usr/bin/env python3
"""Independent Python + SQLite3 equivalent implementation of the external HTTP contract.
Also supports explicit --mutant modes for AC4 adversarial testing without touching reference/.
"""
import argparse
import datetime as dt
import json
import sqlite3
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import urlparse


def utcnow() -> dt.datetime:
    return dt.datetime.now(dt.timezone.utc).replace(microsecond=0)


def fmt_ts(t: dt.datetime) -> str:
    return t.astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_ts(s: str) -> dt.datetime:
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00"))


class GymSQLiteApp:
    def __init__(self, db_path: str, cutoff_minutes: int, seed: int, mutant: str):
        self.db_path = db_path
        self.cutoff_minutes = cutoff_minutes
        self.seed = seed
        self.mutant = mutant
        self.lock = threading.Lock()
        self.mem_waitlist = {}  # Used ONLY when mutant == "inmemory_waitlist"
        self.conn = sqlite3.connect(db_path, check_same_thread=False)
        self.conn.row_factory = sqlite3.Row
        self._init_schema()
        if self.conn.execute("SELECT COUNT(*) FROM classes").fetchone()[0] == 0:
            self.reset(utcnow())

    def _init_schema(self):
        self.conn.executescript(
            """
            CREATE TABLE IF NOT EXISTS members (id TEXT PRIMARY KEY, name TEXT NOT NULL);
            CREATE TABLE IF NOT EXISTS cards (
                id TEXT PRIMARY KEY, member_id TEXT NOT NULL, plan_name TEXT NOT NULL,
                total_credits INT NOT NULL, remaining_credits INT NOT NULL, status TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS classes (
                id TEXT PRIMARY KEY, title TEXT NOT NULL, instructor TEXT NOT NULL,
                studio TEXT NOT NULL, start_time TEXT NOT NULL, end_time TEXT NOT NULL, capacity INT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS bookings (
                id TEXT PRIMARY KEY, class_id TEXT NOT NULL, member_id TEXT NOT NULL,
                card_id TEXT NOT NULL, status TEXT NOT NULL, waitlist_position INT NOT NULL DEFAULT 0,
                penalty_applied INT NOT NULL DEFAULT 0, created_at TEXT NOT NULL, updated_at TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS waitlist (
                id INTEGER PRIMARY KEY AUTOINCREMENT, class_id TEXT NOT NULL,
                booking_id TEXT UNIQUE NOT NULL, member_id TEXT NOT NULL, position INT NOT NULL, created_at TEXT NOT NULL
            );
            CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v INT NOT NULL);
            """
        )
        self.conn.commit()

    def reset(self, anchor: dt.datetime):
        with self.lock:
            self.mem_waitlist = {}
            self.conn.executescript(
                "DELETE FROM waitlist; DELETE FROM bookings; DELETE FROM cards; DELETE FROM classes; DELETE FROM members; DELETE FROM meta;"
            )
            self.conn.execute("INSERT INTO meta (k, v) VALUES ('seq', 0)")
            for i in range(1, 41):
                mid = f"MEM-{i:03d}"
                cid = f"CARD-{i:03d}"
                self.conn.execute("INSERT INTO members VALUES (?, ?)", (mid, f"Member {i:03d}"))
                self.conn.execute("INSERT INTO cards VALUES (?, ?, '10-Class Flex Pack', 10, 10, 'ACTIVE')", (cid, mid))
            defs = [
                ("CLS-YOGA-01", "Morning Vinyasa Flow", "Coach Lin", "Studio A", 240, 60, 2),
                ("CLS-OVERLAP-01", "Core Pilates Express", "Coach Chen", "Studio B", 270, 60, 5),
                ("CLS-ADJACENT-01", "Stretch & Mobility", "Coach Zhao", "Studio A", 300, 60, 5),
                ("CLS-RACE-01", "HIIT Sprint Lab", "Coach Wu", "Studio C", 300, 60, 3),
                ("CLS-LOCKED-01", "Spinning Burn", "Coach Sun", "Cycle Room", 90, 60, 3),
                ("CLS-BOUNDARY-01", "Kettlebell Conditioning", "Coach Zhou", "Functional Zone", 180, 60, 3),
            ]
            for cid, title, inst, studio, off, dur, cap in defs:
                st = anchor + dt.timedelta(minutes=off)
                et = st + dt.timedelta(minutes=dur)
                self.conn.execute("INSERT INTO classes VALUES (?,?,?,?,?,?,?)", (cid, title, inst, studio, fmt_ts(st), fmt_ts(et), cap))
            self.conn.commit()

    def _hydrate_class(self, row):
        cid = row["id"]
        confirmed = self.conn.execute("SELECT COUNT(*) FROM bookings WHERE class_id=? AND status='CONFIRMED'", (cid,)).fetchone()[0]
        if self.mutant == "inmemory_waitlist":
            wl = len(self.mem_waitlist.get(cid, []))
        else:
            wl = self.conn.execute("SELECT COUNT(*) FROM waitlist WHERE class_id=?", (cid,)).fetchone()[0]
        return {
            "id": cid,
            "title": row["title"],
            "instructor": row["instructor"],
            "studio": row["studio"],
            "start_time": row["start_time"],
            "end_time": row["end_time"],
            "capacity": row["capacity"],
            "confirmed_count": confirmed,
            "waitlist_count": wl,
            "available_seats": max(0, row["capacity"] - confirmed),
        }

    def list_classes(self):
        with self.lock:
            rows = self.conn.execute("SELECT * FROM classes ORDER BY id").fetchall()
            return [self._hydrate_class(r) for r in rows]

    def get_class(self, cid: str):
        with self.lock:
            r = self.conn.execute("SELECT * FROM classes WHERE id=?", (cid,)).fetchone()
            return self._hydrate_class(r) if r else None

    def get_waitlist(self, cid: str):
        with self.lock:
            if not self.conn.execute("SELECT 1 FROM classes WHERE id=?", (cid,)).fetchone():
                return None
            if self.mutant == "inmemory_waitlist":
                return list(self.mem_waitlist.get(cid, []))
            rows = self.conn.execute(
                "SELECT booking_id, class_id, member_id, position, created_at FROM waitlist WHERE class_id=? ORDER BY position ASC, created_at ASC",
                (cid,),
            ).fetchall()
            return [dict(r) for r in rows]

    def get_member_cards(self, mid: str):
        with self.lock:
            m = self.conn.execute("SELECT * FROM members WHERE id=?", (mid,)).fetchone()
            if not m:
                return None
            cards = self.conn.execute("SELECT * FROM cards WHERE member_id=? ORDER BY id", (mid,)).fetchall()
            return {
                "member_id": m["id"],
                "member_name": m["name"],
                "cards": [
                    {
                        "card_id": c["id"],
                        "member_id": c["member_id"],
                        "plan_name": c["plan_name"],
                        "total_credits": c["total_credits"],
                        "remaining_credits": c["remaining_credits"],
                        "status": c["status"],
                    }
                    for c in cards
                ],
            }

    def create_booking(self, payload: dict, now: dt.datetime):
        with self.lock:
            cid = payload.get("class_id", "")
            mid = payload.get("member_id", "")
            cls = self.conn.execute("SELECT * FROM classes WHERE id=?", (cid,)).fetchone()
            if not cls:
                return 404, {"code": "NOT_FOUND", "message": "class not found"}
            if not self.conn.execute("SELECT 1 FROM members WHERE id=?", (mid,)).fetchone():
                return 404, {"code": "NOT_FOUND", "message": "member not found"}
            card = self.conn.execute("SELECT * FROM cards WHERE member_id=? AND status='ACTIVE' ORDER BY id LIMIT 1", (mid,)).fetchone()
            if not card or card["remaining_credits"] < 1:
                return 409, {"code": "INSUFFICIENT_CREDITS", "message": "insufficient credits"}

            dup = self.conn.execute(
                "SELECT 1 FROM bookings WHERE class_id=? AND member_id=? AND status IN ('CONFIRMED','WAITLISTED')", (cid, mid)
            ).fetchone()
            if dup:
                return 409, {"code": "ALREADY_BOOKED", "message": "already booked"}

            # Overlap check (disabled in no_overlap_check mutant)
            if self.mutant != "no_overlap_check":
                s1, e1 = parse_ts(cls["start_time"]), parse_ts(cls["end_time"])
                active = self.conn.execute(
                    """
                    SELECT c.start_time, c.end_time FROM bookings b
                    JOIN classes c ON c.id = b.class_id
                    WHERE b.member_id=? AND b.status IN ('CONFIRMED','WAITLISTED')
                    """,
                    (mid,),
                ).fetchall()
                for row in active:
                    s2, e2 = parse_ts(row["start_time"]), parse_ts(row["end_time"])
                    if s1 < e2 and s2 < e1:
                        return 409, {"code": "TIME_SLOT_CONFLICT", "message": "overlapping class"}

            seq = self.conn.execute("SELECT v FROM meta WHERE k='seq'").fetchone()[0] + 1
            self.conn.execute("UPDATE meta SET v=? WHERE k='seq'", (seq,))
            bid = f"SQ-{seq:05d}"
            ts = fmt_ts(now)
            confirmed = self.conn.execute("SELECT COUNT(*) FROM bookings WHERE class_id=? AND status='CONFIRMED'", (cid,)).fetchone()[0]

            # Mutant over_capacity allows confirming 1 extra beyond capacity
            cap_limit = cls["capacity"] + 1 if self.mutant == "over_capacity" else cls["capacity"]

            if confirmed < cap_limit:
                self.conn.execute("UPDATE cards SET remaining_credits = remaining_credits - 1 WHERE id=?", (card["id"],))
                self.conn.execute(
                    "INSERT INTO bookings VALUES (?,?,?,?,?,0,0,?,?)", (bid, cid, mid, card["id"], "CONFIRMED", ts, ts)
                )
                self.conn.commit()
                return 201, {
                    "id": bid, "class_id": cid, "member_id": mid, "card_id": card["id"],
                    "status": "CONFIRMED", "waitlist_position": 0, "penalty_applied": False,
                    "created_at": ts, "updated_at": ts,
                }

            # Enqueue waitlist
            if self.mutant == "inmemory_waitlist":
                q = self.mem_waitlist.setdefault(cid, [])
                pos = (q[-1]["position"] + 1) if q else 1
                q.append({"booking_id": bid, "class_id": cid, "member_id": mid, "position": pos, "created_at": ts})
            else:
                pos = self.conn.execute("SELECT COALESCE(MAX(position),0)+1 FROM waitlist WHERE class_id=?", (cid,)).fetchone()[0]
                self.conn.execute(
                    "INSERT INTO waitlist (class_id, booking_id, member_id, position, created_at) VALUES (?,?,?,?,?)",
                    (cid, bid, mid, pos, ts),
                )
            self.conn.execute(
                "INSERT INTO bookings VALUES (?,?,?,?,?,?,0,?,?)", (bid, cid, mid, card["id"], "WAITLISTED", pos, ts, ts)
            )
            self.conn.commit()
            return 201, {
                "id": bid, "class_id": cid, "member_id": mid, "card_id": card["id"],
                "status": "WAITLISTED", "waitlist_position": pos, "penalty_applied": False,
                "created_at": ts, "updated_at": ts,
            }

    def cancel_booking(self, bid: str, payload: dict, now: dt.datetime):
        with self.lock:
            b = self.conn.execute("SELECT * FROM bookings WHERE id=?", (bid,)).fetchone()
            if not b:
                return 404, {"code": "NOT_FOUND", "message": "booking not found"}
            if b["status"] in ("CANCELLED", "LATE_CANCELLED"):
                return 409, {"code": "ALREADY_CANCELLED", "message": "already cancelled"}

            cls = self.conn.execute("SELECT * FROM classes WHERE id=?", (b["class_id"],)).fetchone()
            ts = fmt_ts(now)
            remaining = parse_ts(cls["start_time"]) - now
            within_cutoff = remaining < dt.timedelta(minutes=self.cutoff_minutes)
            force_penalty = bool(payload.get("force_penalty", False))

            if self.mutant == "missing_cutoff_lock":
                within_cutoff = False

            if b["status"] == "CONFIRMED" and within_cutoff and not force_penalty:
                return 409, {
                    "code": "CANCEL_LOCKED_WITHIN_CUTOFF",
                    "message": "locked within cutoff",
                    "cutoff_minutes": self.cutoff_minutes,
                    "penalty_credits": 1,
                }

            if within_cutoff:
                new_status = "LATE_CANCELLED"
                penalty = True
                refund = 0
            else:
                new_status = "CANCELLED"
                penalty = False
                refund = 1 if b["status"] == "CONFIRMED" else 0
                if refund == 1:
                    self.conn.execute("UPDATE cards SET remaining_credits = remaining_credits + 1 WHERE id=?", (b["card_id"],))

            self.conn.execute(
                "UPDATE bookings SET status=?, penalty_applied=?, updated_at=? WHERE id=?",
                (new_status, 1 if penalty else 0, ts, bid),
            )

            promoted_id = ""
            promoted_member = ""
            if b["status"] == "CONFIRMED" and self.mutant != "cancel_no_release":
                if self.mutant == "inmemory_waitlist":
                    q = self.mem_waitlist.get(b["class_id"], [])
                    if q:
                        entry = q.pop(0)
                        wb = self.conn.execute("SELECT * FROM bookings WHERE id=?", (entry["booking_id"],)).fetchone()
                        if wb and wb["status"] == "WAITLISTED":
                            self.conn.execute("UPDATE cards SET remaining_credits = remaining_credits - 1 WHERE id=?", (wb["card_id"],))
                            self.conn.execute("UPDATE bookings SET status='CONFIRMED', waitlist_position=0, updated_at=? WHERE id=?", (ts, wb["id"]))
                            promoted_id = wb["id"]
                            promoted_member = wb["member_id"]
                else:
                    row = self.conn.execute(
                        "SELECT booking_id, member_id FROM waitlist WHERE class_id=? ORDER BY position ASC, created_at ASC LIMIT 1",
                        (b["class_id"],),
                    ).fetchone()
                    if row:
                        wb = self.conn.execute("SELECT * FROM bookings WHERE id=?", (row["booking_id"],)).fetchone()
                        if wb and wb["status"] == "WAITLISTED":
                            self.conn.execute("UPDATE cards SET remaining_credits = remaining_credits - 1 WHERE id=?", (wb["card_id"],))
                            self.conn.execute("UPDATE bookings SET status='CONFIRMED', waitlist_position=0, updated_at=? WHERE id=?", (ts, wb["id"]))
                            self.conn.execute("DELETE FROM waitlist WHERE booking_id=?", (wb["id"],))
                            promoted_id = wb["id"]
                            promoted_member = wb["member_id"]

            self.conn.commit()
            return 200, {
                "booking": {
                    "id": b["id"], "class_id": b["class_id"], "member_id": b["member_id"],
                    "card_id": b["card_id"], "status": new_status, "waitlist_position": 0,
                    "penalty_applied": penalty, "created_at": b["created_at"], "updated_at": ts,
                },
                "penalty_applied": penalty,
                "credit_refunded": refund,
                "promoted_booking_id": promoted_id,
                "promoted_member_id": promoted_member,
            }


def make_handler(app: GymSQLiteApp):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, format, *args):
            return

        def _send(self, code: int, body: dict):
            raw = json.dumps(body).encode("utf-8")
            self.send_response(code)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _now(self) -> dt.datetime:
            raw = self.headers.get("X-Test-Now")
            if raw:
                try:
                    return parse_ts(raw)
                except Exception:
                    pass
            return utcnow()

        def _body(self) -> dict:
            length = int(self.headers.get("Content-Length", "0"))
            if length <= 0:
                return {}
            return json.loads(self.rfile.read(length).decode("utf-8"))

        def do_GET(self):
            path = urlparse(self.path).path.rstrip("/")
            if path == "/healthz":
                self._send(200, {
                    "status": "ok", "service": "sqlite-equiv-api",
                    "dependencies": {"booking_service": "ok", "waitlist_worker": "ok"},
                    "cutoff_minutes": app.cutoff_minutes, "seed": app.seed,
                })
                return
            if path == "/api/v1/classes":
                self._send(200, {"classes": app.list_classes()})
                return
            parts = path.split("/")
            if len(parts) == 5 and parts[:4] == ["", "api", "v1", "classes"]:
                cls = app.get_class(parts[4])
                self._send(200, cls) if cls else self._send(404, {"code": "NOT_FOUND"})
                return
            if len(parts) == 6 and parts[:4] == ["", "api", "v1", "classes"] and parts[5] == "waitlist":
                wl = app.get_waitlist(parts[4])
                self._send(200, {"class_id": parts[4], "waitlist": wl}) if wl is not None else self._send(404, {"code": "NOT_FOUND"})
                return
            if len(parts) == 6 and parts[:4] == ["", "api", "v1", "members"] and parts[5] == "cards":
                res = app.get_member_cards(parts[4])
                self._send(200, res) if res else self._send(404, {"code": "NOT_FOUND"})
                return
            self._send(404, {"code": "NOT_FOUND"})

        def do_POST(self):
            path = urlparse(self.path).path.rstrip("/")
            if path == "/internal/reset":
                app.reset(self._now())
                self._send(200, {"status": "reset", "seed": app.seed})
                return
            if path == "/api/v1/bookings":
                code, res = app.create_booking(self._body(), self._now())
                self._send(code, res)
                return
            parts = path.split("/")
            if len(parts) == 6 and parts[:4] == ["", "api", "v1", "bookings"] and parts[5] == "cancel":
                code, res = app.cancel_booking(parts[4], self._body(), self._now())
                self._send(code, res)
                return
            self._send(404, {"code": "NOT_FOUND"})

    return Handler


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--port", type=int, default=18090)
    parser.add_argument("--db", required=True)
    parser.add_argument("--cutoff-minutes", type=int, default=120)
    parser.add_argument("--seed", type=int, default=19765)
    parser.add_argument("--mutant", default="none")
    args = parser.parse_args()

    app = GymSQLiteApp(args.db, args.cutoff_minutes, args.seed, args.mutant)
    srv = ThreadingHTTPServer(("127.0.0.1", args.port), make_handler(app))
    srv.serve_forever()


if __name__ == "__main__":
    main()
