-- 002_waitlist_and_status.sql (Requirement Change Migration)
-- Extends booking_status state machine, adds persistent FIFO waitlist table & index,
-- adds promotion outbox for waitlist-worker, and indexes active member bookings for overlap checks.

ALTER TABLE bookings DROP CONSTRAINT IF EXISTS bookings_status_check;
ALTER TABLE bookings
    ADD CONSTRAINT bookings_status_check
    CHECK (status IN ('CONFIRMED', 'WAITLISTED', 'CANCELLED', 'LATE_CANCELLED'));

ALTER TABLE bookings
    ADD COLUMN IF NOT EXISTS waitlist_position INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS penalty_applied BOOLEAN NOT NULL DEFAULT FALSE;

CREATE TABLE IF NOT EXISTS waitlist_entries (
    id BIGSERIAL PRIMARY KEY,
    class_id TEXT NOT NULL REFERENCES group_classes(id) ON DELETE CASCADE,
    booking_id TEXT NOT NULL UNIQUE REFERENCES bookings(id) ON DELETE CASCADE,
    member_id TEXT NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    position INT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_waitlist_class_fifo
    ON waitlist_entries (class_id, position ASC, created_at ASC);

CREATE INDEX IF NOT EXISTS idx_bookings_member_active
    ON bookings (member_id, status)
    WHERE status IN ('CONFIRMED', 'WAITLISTED');

CREATE TABLE IF NOT EXISTS promotion_events (
    id BIGSERIAL PRIMARY KEY,
    booking_id TEXT NOT NULL REFERENCES bookings(id) ON DELETE CASCADE,
    class_id TEXT NOT NULL REFERENCES group_classes(id) ON DELETE CASCADE,
    member_id TEXT NOT NULL REFERENCES members(id) ON DELETE CASCADE,
    dispatched BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_promotion_events_pending
    ON promotion_events (dispatched, created_at ASC);
