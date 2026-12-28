package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"clawhunt-19765/gym-booking/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound            = errors.New("NOT_FOUND")
	ErrAlreadyBooked       = errors.New("ALREADY_BOOKED")
	ErrAlreadyCancelled    = errors.New("ALREADY_CANCELLED")
	ErrInsufficientCredits = errors.New("INSUFFICIENT_CREDITS")
	ErrTimeSlotConflict    = errors.New("TIME_SLOT_CONFLICT")
	ErrCancelWindowLocked  = errors.New("CANCEL_LOCKED_WITHIN_CUTOFF")
)

type Store interface {
	BackendName() string
	Ping(ctx context.Context) error
	Reset(ctx context.Context, seed int64, anchor time.Time) error
	ListClasses(ctx context.Context) ([]model.GroupClass, error)
	GetClass(ctx context.Context, classID string) (model.GroupClass, error)
	GetClassWaitlist(ctx context.Context, classID string) ([]model.WaitlistEntry, error)
	GetMemberCards(ctx context.Context, memberID string) (model.Member, []model.MembershipCard, error)
	GetMemberBookings(ctx context.Context, memberID string) ([]model.Booking, error)
	GetBooking(ctx context.Context, bookingID string) (model.Booking, error)
	CreateBooking(ctx context.Context, req model.CreateBookingRequest, now time.Time) (model.Booking, error)
	CancelBooking(ctx context.Context, bookingID string, req model.CancelBookingRequest, cutoff time.Duration, now time.Time) (model.CancelBookingResponse, error)
	DispatchPendingPromotions(ctx context.Context) (int, error)
	Close()
}

func intervalsOverlap(aStart, aEnd, bStart, bEnd time.Time) bool {
	return aStart.Before(bEnd) && bStart.Before(aEnd)
}

type stateSnapshot struct {
	Seed            int64                           `json:"seed"`
	Seq             int64                           `json:"seq"`
	EventSeq        int64                           `json:"event_seq"`
	WaitlistNextPos map[string]int                  `json:"waitlist_next_pos"`
	Members         map[string]model.Member         `json:"members"`
	Cards           map[string]model.MembershipCard `json:"cards"`
	Classes         map[string]model.GroupClass     `json:"classes"`
	Bookings        map[string]model.Booking        `json:"bookings"`
	Waitlist        map[string][]model.WaitlistEntry `json:"waitlist"`
	Events          []model.PromotionEvent          `json:"events"`
}

func buildSeedSnapshot(seed int64, anchor time.Time) stateSnapshot {
	base := anchor.UTC().Truncate(time.Second)
	snap := stateSnapshot{
		Seed:            seed,
		Seq:             0,
		EventSeq:        0,
		WaitlistNextPos: make(map[string]int),
		Members:         make(map[string]model.Member, 40),
		Cards:           make(map[string]model.MembershipCard, 40),
		Classes:         make(map[string]model.GroupClass, 6),
		Bookings:        make(map[string]model.Booking),
		Waitlist:        make(map[string][]model.WaitlistEntry),
		Events:          []model.PromotionEvent{},
	}
	for i := 1; i <= 40; i++ {
		mid := fmt.Sprintf("MEM-%03d", i)
		cid := fmt.Sprintf("CARD-%03d", i)
		snap.Members[mid] = model.Member{
			ID:   mid,
			Name: fmt.Sprintf("Member %03d", i),
		}
		snap.Cards[cid] = model.MembershipCard{
			CardID:           cid,
			MemberID:         mid,
			PlanName:         "10-Class Flex Pack",
			TotalCredits:     10,
			RemainingCredits: 10,
			Status:           "ACTIVE",
		}
	}
	defs := []struct {
		id         string
		title      string
		instructor string
		studio     string
		startMin   int
		durMin     int
		cap        int
	}{
		{"CLS-YOGA-01", "Morning Vinyasa Flow", "Coach Lin", "Studio A", 240, 60, 2},
		{"CLS-OVERLAP-01", "Core Pilates Express", "Coach Chen", "Studio B", 270, 60, 5},
		{"CLS-ADJACENT-01", "Stretch & Mobility", "Coach Zhao", "Studio A", 300, 60, 5},
		{"CLS-RACE-01", "HIIT Sprint Lab", "Coach Wu", "Studio C", 300, 60, 3},
		{"CLS-LOCKED-01", "Spinning Burn", "Coach Sun", "Cycle Room", 90, 60, 3},
		{"CLS-BOUNDARY-01", "Kettlebell Conditioning", "Coach Zhou", "Functional Zone", 180, 60, 3},
	}
	for _, d := range defs {
		st := base.Add(time.Duration(d.startMin) * time.Minute)
		snap.Classes[d.id] = model.GroupClass{
			ID:             d.id,
			Title:          d.title,
			Instructor:     d.instructor,
			Studio:         d.studio,
			StartTime:      st,
			EndTime:        st.Add(time.Duration(d.durMin) * time.Minute),
			Capacity:       d.cap,
			AvailableSeats: d.cap,
		}
	}
	return snap
}

// FileStore provides durable atomic file-backed persistence (atomic rename) with identical semantics to PostgresStore.
type FileStore struct {
	mu   sync.Mutex
	path string
	snap stateSnapshot
}

func NewFileStore(path string, seed int64) (*FileStore, error) {
	fs := &FileStore{path: path}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		if err := json.Unmarshal(data, &fs.snap); err == nil && len(fs.snap.Classes) > 0 {
			if fs.snap.Waitlist == nil {
				fs.snap.Waitlist = make(map[string][]model.WaitlistEntry)
			}
			if fs.snap.WaitlistNextPos == nil {
				fs.snap.WaitlistNextPos = make(map[string]int)
			}
			return fs, nil
		}
	}
	if err := fs.Reset(context.Background(), seed, time.Now().UTC()); err != nil {
		return nil, err
	}
	return fs, nil
}

func (s *FileStore) BackendName() string     { return "file" }
func (s *FileStore) Ping(context.Context) error { return nil }
func (s *FileStore) Close()                  {}

func (s *FileStore) persistLocked() error {
	raw, err := json.Marshal(s.snap)
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *FileStore) Reset(_ context.Context, seed int64, anchor time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap = buildSeedSnapshot(seed, anchor)
	return s.persistLocked()
}

func (s *FileStore) hydrateClassLocked(c model.GroupClass) model.GroupClass {
	confirmed := 0
	for _, b := range s.snap.Bookings {
		if b.ClassID == c.ID && b.Status == model.StatusConfirmed {
			confirmed++
		}
	}
	wl := len(s.snap.Waitlist[c.ID])
	c.ConfirmedCount = confirmed
	c.WaitlistCount = wl
	avail := c.Capacity - confirmed
	if avail < 0 {
		avail = 0
	}
	c.AvailableSeats = avail
	return c
}

func (s *FileStore) ListClasses(_ context.Context) ([]model.GroupClass, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]model.GroupClass, 0, len(s.snap.Classes))
	for _, c := range s.snap.Classes {
		out = append(out, s.hydrateClassLocked(c))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (s *FileStore) GetClass(_ context.Context, classID string) (model.GroupClass, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.snap.Classes[classID]
	if !ok {
		return model.GroupClass{}, ErrNotFound
	}
	return s.hydrateClassLocked(c), nil
}

func (s *FileStore) GetClassWaitlist(_ context.Context, classID string) ([]model.WaitlistEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.snap.Classes[classID]; !ok {
		return nil, ErrNotFound
	}
	entries := append([]model.WaitlistEntry(nil), s.snap.Waitlist[classID]...)
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Position != entries[j].Position {
			return entries[i].Position < entries[j].Position
		}
		return entries[i].CreatedAt.Before(entries[j].CreatedAt)
	})
	return entries, nil
}

func (s *FileStore) GetMemberCards(_ context.Context, memberID string) (model.Member, []model.MembershipCard, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.snap.Members[memberID]
	if !ok {
		return model.Member{}, nil, ErrNotFound
	}
	var cards []model.MembershipCard
	for _, card := range s.snap.Cards {
		if card.MemberID == memberID {
			cards = append(cards, card)
		}
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].CardID < cards[j].CardID })
	return m, cards, nil
}

func (s *FileStore) GetMemberBookings(_ context.Context, memberID string) ([]model.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.snap.Members[memberID]; !ok {
		return nil, ErrNotFound
	}
	var out []model.Booking
	for _, b := range s.snap.Bookings {
		if b.MemberID == memberID {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (s *FileStore) GetBooking(_ context.Context, bookingID string) (model.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.snap.Bookings[bookingID]
	if !ok {
		return model.Booking{}, ErrNotFound
	}
	return b, nil
}

func (s *FileStore) CreateBooking(_ context.Context, req model.CreateBookingRequest, now time.Time) (model.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cls, ok := s.snap.Classes[req.ClassID]
	if !ok {
		return model.Booking{}, ErrNotFound
	}
	if _, ok := s.snap.Members[req.MemberID]; !ok {
		return model.Booking{}, ErrNotFound
	}

	var card model.MembershipCard
	foundCard := false
	for _, c := range s.snap.Cards {
		if c.MemberID == req.MemberID && c.Status == "ACTIVE" && (req.CardID == "" || c.CardID == req.CardID) {
			card = c
			foundCard = true
			break
		}
	}
	if !foundCard {
		return model.Booking{}, ErrNotFound
	}
	if card.RemainingCredits < 1 {
		return model.Booking{}, ErrInsufficientCredits
	}

	// Check duplicate active booking and overlapping time-slot conflict
	confirmed := 0
	for _, b := range s.snap.Bookings {
		if b.Status != model.StatusConfirmed && b.Status != model.StatusWaitlisted {
			continue
		}
		if b.ClassID == req.ClassID {
			if b.MemberID == req.MemberID {
				return model.Booking{}, ErrAlreadyBooked
			}
			if b.Status == model.StatusConfirmed {
				confirmed++
			}
		} else if b.MemberID == req.MemberID {
			otherCls, exists := s.snap.Classes[b.ClassID]
			if exists && intervalsOverlap(cls.StartTime, cls.EndTime, otherCls.StartTime, otherCls.EndTime) {
				return model.Booking{}, ErrTimeSlotConflict
			}
		}
	}

	s.snap.Seq++
	bookingID := fmt.Sprintf("BK-%05d", s.snap.Seq)
	ts := now.UTC()

	if confirmed < cls.Capacity {
		booking := model.Booking{
			ID:        bookingID,
			ClassID:   req.ClassID,
			MemberID:  req.MemberID,
			CardID:    card.CardID,
			Status:    model.StatusConfirmed,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		card.RemainingCredits--
		s.snap.Cards[card.CardID] = card
		s.snap.Bookings[booking.ID] = booking
		if err := s.persistLocked(); err != nil {
			return model.Booking{}, err
		}
		return booking, nil
	}

	// Class is full -> enqueue into persistent FIFO waitlist (credit deducted upon promotion)
	pos := s.snap.WaitlistNextPos[req.ClassID] + 1
	s.snap.WaitlistNextPos[req.ClassID] = pos
	booking := model.Booking{
		ID:               bookingID,
		ClassID:          req.ClassID,
		MemberID:         req.MemberID,
		CardID:           card.CardID,
		Status:           model.StatusWaitlisted,
		WaitlistPosition: pos,
		CreatedAt:        ts,
		UpdatedAt:        ts,
	}
	s.snap.Bookings[booking.ID] = booking
	s.snap.Waitlist[req.ClassID] = append(s.snap.Waitlist[req.ClassID], model.WaitlistEntry{
		BookingID: booking.ID,
		ClassID:   req.ClassID,
		MemberID:  req.MemberID,
		Position:  pos,
		CreatedAt: ts,
	})
	if err := s.persistLocked(); err != nil {
		return model.Booking{}, err
	}
	return booking, nil
}

func (s *FileStore) CancelBooking(_ context.Context, bookingID string, req model.CancelBookingRequest, cutoff time.Duration, now time.Time) (model.CancelBookingResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b, ok := s.snap.Bookings[bookingID]
	if !ok {
		return model.CancelBookingResponse{}, ErrNotFound
	}
	if b.Status == model.StatusCancelled || b.Status == model.StatusLateCancelled {
		return model.CancelBookingResponse{}, ErrAlreadyCancelled
	}

	ts := now.UTC()

	// Cancelling a waitlisted booking simply removes it from the FIFO queue
	if b.Status == model.StatusWaitlisted {
		b.Status = model.StatusCancelled
		b.WaitlistPosition = 0
		b.UpdatedAt = ts
		s.snap.Bookings[b.ID] = b
		s.removeFromWaitlistLocked(b.ClassID, b.ID)
		if err := s.persistLocked(); err != nil {
			return model.CancelBookingResponse{}, err
		}
		return model.CancelBookingResponse{
			Booking:        b,
			PenaltyApplied: false,
			CreditRefunded: 0,
		}, nil
	}

	cls, ok := s.snap.Classes[b.ClassID]
	if !ok {
		return model.CancelBookingResponse{}, ErrNotFound
	}

	remaining := cls.StartTime.Sub(ts)
	withinCutoff := remaining < cutoff

	if withinCutoff && !req.ForcePenalty {
		return model.CancelBookingResponse{}, ErrCancelWindowLocked
	}

	var penaltyApplied bool
	var creditRefunded int
	if withinCutoff {
		b.Status = model.StatusLateCancelled
		b.PenaltyApplied = true
		penaltyApplied = true
		creditRefunded = 0
	} else {
		b.Status = model.StatusCancelled
		b.PenaltyApplied = false
		penaltyApplied = false
		creditRefunded = 1
		if card, exists := s.snap.Cards[b.CardID]; exists {
			card.RemainingCredits++
			s.snap.Cards[b.CardID] = card
		}
	}
	b.UpdatedAt = ts
	s.snap.Bookings[b.ID] = b

	// Atomic FIFO waitlist promotion inside the same lock/transaction
	var promotedID, promotedMember string
	confirmed := 0
	for _, existing := range s.snap.Bookings {
		if existing.ClassID == b.ClassID && existing.Status == model.StatusConfirmed {
			confirmed++
		}
	}
	if confirmed < cls.Capacity {
		promotedID, promotedMember = s.promoteNextWaitlistLocked(b.ClassID, ts)
	}

	if err := s.persistLocked(); err != nil {
		return model.CancelBookingResponse{}, err
	}
	return model.CancelBookingResponse{
		Booking:          b,
		PenaltyApplied:   penaltyApplied,
		CreditRefunded:   creditRefunded,
		PromotedBooking:  promotedID,
		PromotedMemberID: promotedMember,
	}, nil
}

func (s *FileStore) removeFromWaitlistLocked(classID, bookingID string) {
	q := s.snap.Waitlist[classID]
	filtered := q[:0]
	for _, entry := range q {
		if entry.BookingID != bookingID {
			filtered = append(filtered, entry)
		}
	}
	s.snap.Waitlist[classID] = filtered
}

func (s *FileStore) promoteNextWaitlistLocked(classID string, ts time.Time) (string, string) {
	q := s.snap.Waitlist[classID]
	if len(q) == 0 {
		return "", ""
	}
	sort.Slice(q, func(i, j int) bool {
		if q[i].Position != q[j].Position {
			return q[i].Position < q[j].Position
		}
		return q[i].CreatedAt.Before(q[j].CreatedAt)
	})
	for idx, entry := range q {
		wb, ok := s.snap.Bookings[entry.BookingID]
		if !ok || wb.Status != model.StatusWaitlisted {
			continue
		}
		card, ok := s.snap.Cards[wb.CardID]
		if !ok || card.RemainingCredits < 1 {
			continue
		}
		card.RemainingCredits--
		s.snap.Cards[card.CardID] = card
		wb.Status = model.StatusConfirmed
		wb.WaitlistPosition = 0
		wb.UpdatedAt = ts
		s.snap.Bookings[wb.ID] = wb
		s.snap.Waitlist[classID] = append(q[:idx], q[idx+1:]...)

		s.snap.EventSeq++
		s.snap.Events = append(s.snap.Events, model.PromotionEvent{
			ID:         s.snap.EventSeq,
			BookingID:  wb.ID,
			ClassID:    wb.ClassID,
			MemberID:   wb.MemberID,
			Dispatched: false,
			CreatedAt:  ts,
		})
		return wb.ID, wb.MemberID
	}
	return "", ""
}

func (s *FileStore) DispatchPendingPromotions(_ context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	dispatched := 0
	for i := range s.snap.Events {
		if !s.snap.Events[i].Dispatched {
			s.snap.Events[i].Dispatched = true
			dispatched++
		}
	}
	if dispatched > 0 {
		if err := s.persistLocked(); err != nil {
			return 0, err
		}
	}
	return dispatched, nil
}

// PostgresStore implements full ACID PostgreSQL 16 persistence via pgx/v5 with row-level FOR UPDATE locking.
type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &PostgresStore{pool: pool}, nil
}

func (p *PostgresStore) BackendName() string            { return "postgres" }
func (p *PostgresStore) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }
func (p *PostgresStore) Close()                         { p.pool.Close() }

func (p *PostgresStore) Reset(ctx context.Context, seed int64, anchor time.Time) error {
	snap := buildSeedSnapshot(seed, anchor)
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `TRUNCATE promotion_events, waitlist_entries, bookings, membership_cards, group_classes, members RESTART IDENTITY CASCADE`); err != nil {
		return err
	}
	for _, m := range snap.Members {
		if _, err := tx.Exec(ctx, `INSERT INTO members (id, name) VALUES ($1, $2)`, m.ID, m.Name); err != nil {
			return err
		}
	}
	for _, c := range snap.Cards {
		if _, err := tx.Exec(ctx, `INSERT INTO membership_cards (id, member_id, plan_name, total_credits, remaining_credits, status) VALUES ($1,$2,$3,$4,$5,$6)`,
			c.CardID, c.MemberID, c.PlanName, c.TotalCredits, c.RemainingCredits, c.Status); err != nil {
			return err
		}
	}
	for _, cls := range snap.Classes {
		if _, err := tx.Exec(ctx, `INSERT INTO group_classes (id, title, instructor, studio, start_time, end_time, capacity) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			cls.ID, cls.Title, cls.Instructor, cls.Studio, cls.StartTime, cls.EndTime, cls.Capacity); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (p *PostgresStore) ListClasses(ctx context.Context) ([]model.GroupClass, error) {
	rows, err := p.pool.Query(ctx, `
		SELECT c.id, c.title, c.instructor, c.studio, c.start_time, c.end_time, c.capacity,
		       COUNT(b.id) FILTER (WHERE b.status = 'CONFIRMED') AS confirmed_count,
		       COUNT(b.id) FILTER (WHERE b.status = 'WAITLISTED') AS waitlist_count
		FROM group_classes c
		LEFT JOIN bookings b ON b.class_id = c.id
		GROUP BY c.id
		ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.GroupClass
	for rows.Next() {
		var c model.GroupClass
		if err := rows.Scan(&c.ID, &c.Title, &c.Instructor, &c.Studio, &c.StartTime, &c.EndTime, &c.Capacity, &c.ConfirmedCount, &c.WaitlistCount); err != nil {
			return nil, err
		}
		c.AvailableSeats = c.Capacity - c.ConfirmedCount
		if c.AvailableSeats < 0 {
			c.AvailableSeats = 0
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (p *PostgresStore) GetClass(ctx context.Context, classID string) (model.GroupClass, error) {
	var c model.GroupClass
	err := p.pool.QueryRow(ctx, `
		SELECT c.id, c.title, c.instructor, c.studio, c.start_time, c.end_time, c.capacity,
		       COUNT(b.id) FILTER (WHERE b.status = 'CONFIRMED') AS confirmed_count,
		       COUNT(b.id) FILTER (WHERE b.status = 'WAITLISTED') AS waitlist_count
		FROM group_classes c
		LEFT JOIN bookings b ON b.class_id = c.id
		WHERE c.id = $1
		GROUP BY c.id`, classID).Scan(&c.ID, &c.Title, &c.Instructor, &c.Studio, &c.StartTime, &c.EndTime, &c.Capacity, &c.ConfirmedCount, &c.WaitlistCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.GroupClass{}, ErrNotFound
	}
	if err != nil {
		return model.GroupClass{}, err
	}
	c.AvailableSeats = c.Capacity - c.ConfirmedCount
	if c.AvailableSeats < 0 {
		c.AvailableSeats = 0
	}
	return c, nil
}

func (p *PostgresStore) GetClassWaitlist(ctx context.Context, classID string) ([]model.WaitlistEntry, error) {
	var exists bool
	if err := p.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM group_classes WHERE id = $1)`, classID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	rows, err := p.pool.Query(ctx, `
		SELECT booking_id, class_id, member_id, position, created_at
		FROM waitlist_entries
		WHERE class_id = $1
		ORDER BY position ASC, created_at ASC`, classID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []model.WaitlistEntry{}
	for rows.Next() {
		var e model.WaitlistEntry
		if err := rows.Scan(&e.BookingID, &e.ClassID, &e.MemberID, &e.Position, &e.CreatedAt); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (p *PostgresStore) GetMemberCards(ctx context.Context, memberID string) (model.Member, []model.MembershipCard, error) {
	var m model.Member
	err := p.pool.QueryRow(ctx, `SELECT id, name FROM members WHERE id = $1`, memberID).Scan(&m.ID, &m.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Member{}, nil, ErrNotFound
	}
	if err != nil {
		return model.Member{}, nil, err
	}
	rows, err := p.pool.Query(ctx, `SELECT id, member_id, plan_name, total_credits, remaining_credits, status FROM membership_cards WHERE member_id = $1 ORDER BY id`, memberID)
	if err != nil {
		return model.Member{}, nil, err
	}
	defer rows.Close()
	var cards []model.MembershipCard
	for rows.Next() {
		var card model.MembershipCard
		if err := rows.Scan(&card.CardID, &card.MemberID, &card.PlanName, &card.TotalCredits, &card.RemainingCredits, &card.Status); err != nil {
			return model.Member{}, nil, err
		}
		cards = append(cards, card)
	}
	return m, cards, rows.Err()
}

func (p *PostgresStore) GetMemberBookings(ctx context.Context, memberID string) ([]model.Booking, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, class_id, member_id, card_id, status, waitlist_position, penalty_applied, created_at, updated_at FROM bookings WHERE member_id = $1 ORDER BY created_at`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Booking
	for rows.Next() {
		var b model.Booking
		if err := rows.Scan(&b.ID, &b.ClassID, &b.MemberID, &b.CardID, &b.Status, &b.WaitlistPosition, &b.PenaltyApplied, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (p *PostgresStore) GetBooking(ctx context.Context, bookingID string) (model.Booking, error) {
	var b model.Booking
	err := p.pool.QueryRow(ctx, `SELECT id, class_id, member_id, card_id, status, waitlist_position, penalty_applied, created_at, updated_at FROM bookings WHERE id = $1`, bookingID).
		Scan(&b.ID, &b.ClassID, &b.MemberID, &b.CardID, &b.Status, &b.WaitlistPosition, &b.PenaltyApplied, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Booking{}, ErrNotFound
	}
	return b, err
}

func (p *PostgresStore) CreateBooking(ctx context.Context, req model.CreateBookingRequest, now time.Time) (model.Booking, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return model.Booking{}, err
	}
	defer tx.Rollback(ctx)

	// Row-level lock on target class prevents race conditions on capacity and waitlist ordering
	var cls model.GroupClass
	if err := tx.QueryRow(ctx, `SELECT id, start_time, end_time, capacity FROM group_classes WHERE id = $1 FOR UPDATE`, req.ClassID).
		Scan(&cls.ID, &cls.StartTime, &cls.EndTime, &cls.Capacity); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, ErrNotFound
		}
		return model.Booking{}, err
	}

	// Lock member row to serialize overlap checks for the same member
	var memberID string
	if err := tx.QueryRow(ctx, `SELECT id FROM members WHERE id = $1 FOR UPDATE`, req.MemberID).Scan(&memberID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, ErrNotFound
		}
		return model.Booking{}, err
	}

	var cardID string
	var remaining int
	if err := tx.QueryRow(ctx, `SELECT id, remaining_credits FROM membership_cards WHERE member_id = $1 AND status = 'ACTIVE' ORDER BY id LIMIT 1 FOR UPDATE`, req.MemberID).Scan(&cardID, &remaining); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, ErrNotFound
		}
		return model.Booking{}, err
	}
	if remaining < 1 {
		return model.Booking{}, ErrInsufficientCredits
	}

	// Check duplicate active booking on same class
	var dupCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM bookings WHERE class_id = $1 AND member_id = $2 AND status IN ('CONFIRMED','WAITLISTED')`, req.ClassID, req.MemberID).Scan(&dupCount); err != nil {
		return model.Booking{}, err
	}
	if dupCount > 0 {
		return model.Booking{}, ErrAlreadyBooked
	}

	// Check overlapping time slot conflict with any active booking of this member
	var overlapCount int
	if err := tx.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM bookings b
		JOIN group_classes c ON c.id = b.class_id
		WHERE b.member_id = $1
		  AND b.status IN ('CONFIRMED','WAITLISTED')
		  AND c.start_time < $3
		  AND $2 < c.end_time`, req.MemberID, cls.StartTime, cls.EndTime).Scan(&overlapCount); err != nil {
		return model.Booking{}, err
	}
	if overlapCount > 0 {
		return model.Booking{}, ErrTimeSlotConflict
	}

	var confirmed int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM bookings WHERE class_id = $1 AND status = 'CONFIRMED'`, req.ClassID).Scan(&confirmed); err != nil {
		return model.Booking{}, err
	}

	bookingID := fmt.Sprintf("BK-%d", now.UnixNano())
	ts := now.UTC()

	if confirmed < cls.Capacity {
		b := model.Booking{
			ID:        bookingID,
			ClassID:   req.ClassID,
			MemberID:  req.MemberID,
			CardID:    cardID,
			Status:    model.StatusConfirmed,
			CreatedAt: ts,
			UpdatedAt: ts,
		}
		if _, err := tx.Exec(ctx, `UPDATE membership_cards SET remaining_credits = remaining_credits - 1 WHERE id = $1`, cardID); err != nil {
			return model.Booking{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO bookings (id, class_id, member_id, card_id, status, waitlist_position, penalty_applied, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,0,false,$6,$7)`,
			b.ID, b.ClassID, b.MemberID, b.CardID, b.Status, b.CreatedAt, b.UpdatedAt); err != nil {
			return model.Booking{}, err
		}
		return b, tx.Commit(ctx)
	}

	// Enqueue into persistent waitlist_entries in strict FIFO order
	var nextPos int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(position), 0) + 1 FROM waitlist_entries WHERE class_id = $1`, req.ClassID).Scan(&nextPos); err != nil {
		return model.Booking{}, err
	}
	b := model.Booking{
		ID:               bookingID,
		ClassID:          req.ClassID,
		MemberID:         req.MemberID,
		CardID:           cardID,
		Status:           model.StatusWaitlisted,
		WaitlistPosition: nextPos,
		CreatedAt:        ts,
		UpdatedAt:        ts,
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bookings (id, class_id, member_id, card_id, status, waitlist_position, penalty_applied, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,false,$7,$8)`,
		b.ID, b.ClassID, b.MemberID, b.CardID, b.Status, b.WaitlistPosition, b.CreatedAt, b.UpdatedAt); err != nil {
		return model.Booking{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO waitlist_entries (class_id, booking_id, member_id, position, created_at) VALUES ($1,$2,$3,$4,$5)`,
		b.ClassID, b.ID, b.MemberID, nextPos, ts); err != nil {
		return model.Booking{}, err
	}
	return b, tx.Commit(ctx)
}

func (p *PostgresStore) CancelBooking(ctx context.Context, bookingID string, req model.CancelBookingRequest, cutoff time.Duration, now time.Time) (model.CancelBookingResponse, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return model.CancelBookingResponse{}, err
	}
	defer tx.Rollback(ctx)

	var b model.Booking
	if err := tx.QueryRow(ctx, `SELECT id, class_id, member_id, card_id, status, waitlist_position, penalty_applied, created_at, updated_at FROM bookings WHERE id = $1 FOR UPDATE`, bookingID).
		Scan(&b.ID, &b.ClassID, &b.MemberID, &b.CardID, &b.Status, &b.WaitlistPosition, &b.PenaltyApplied, &b.CreatedAt, &b.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.CancelBookingResponse{}, ErrNotFound
		}
		return model.CancelBookingResponse{}, err
	}
	if b.Status == model.StatusCancelled || b.Status == model.StatusLateCancelled {
		return model.CancelBookingResponse{}, ErrAlreadyCancelled
	}

	// Lock class row to make cancel + FIFO promotion atomic
	var startTime time.Time
	var capacity int
	if err := tx.QueryRow(ctx, `SELECT start_time, capacity FROM group_classes WHERE id = $1 FOR UPDATE`, b.ClassID).Scan(&startTime, &capacity); err != nil {
		return model.CancelBookingResponse{}, err
	}

	ts := now.UTC()
	if b.Status == model.StatusWaitlisted {
		b.Status = model.StatusCancelled
		b.WaitlistPosition = 0
		b.UpdatedAt = ts
		if _, err := tx.Exec(ctx, `DELETE FROM waitlist_entries WHERE booking_id = $1`, b.ID); err != nil {
			return model.CancelBookingResponse{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE bookings SET status = 'CANCELLED', waitlist_position = 0, updated_at = $2 WHERE id = $1`, b.ID, ts); err != nil {
			return model.CancelBookingResponse{}, err
		}
		return model.CancelBookingResponse{Booking: b}, tx.Commit(ctx)
	}

	withinCutoff := startTime.Sub(ts) < cutoff
	if withinCutoff && !req.ForcePenalty {
		return model.CancelBookingResponse{}, ErrCancelWindowLocked
	}

	var penaltyApplied bool
	var creditRefunded int
	if withinCutoff {
		b.Status = model.StatusLateCancelled
		b.PenaltyApplied = true
		penaltyApplied = true
		creditRefunded = 0
	} else {
		b.Status = model.StatusCancelled
		b.PenaltyApplied = false
		penaltyApplied = false
		creditRefunded = 1
		if _, err := tx.Exec(ctx, `UPDATE membership_cards SET remaining_credits = remaining_credits + 1 WHERE id = $1`, b.CardID); err != nil {
			return model.CancelBookingResponse{}, err
		}
	}
	b.UpdatedAt = ts
	if _, err := tx.Exec(ctx, `UPDATE bookings SET status = $2, penalty_applied = $3, updated_at = $4 WHERE id = $1`,
		b.ID, b.Status, b.PenaltyApplied, ts); err != nil {
		return model.CancelBookingResponse{}, err
	}

	// Atomic FIFO waitlist promotion
	var promotedID, promotedMember string
	var confirmed int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM bookings WHERE class_id = $1 AND status = 'CONFIRMED'`, b.ClassID).Scan(&confirmed); err != nil {
		return model.CancelBookingResponse{}, err
	}
	if confirmed < capacity {
		var wBookingID, wMemberID, wCardID string
		err := tx.QueryRow(ctx, `
			SELECT w.booking_id, w.member_id, bk.card_id
			FROM waitlist_entries w
			JOIN bookings bk ON bk.id = w.booking_id
			JOIN membership_cards mc ON mc.id = bk.card_id
			WHERE w.class_id = $1 AND bk.status = 'WAITLISTED' AND mc.remaining_credits >= 1
			ORDER BY w.position ASC, w.created_at ASC
			LIMIT 1
			FOR UPDATE OF w SKIP LOCKED`, b.ClassID).Scan(&wBookingID, &wMemberID, &wCardID)
		if err == nil {
			if _, err := tx.Exec(ctx, `UPDATE membership_cards SET remaining_credits = remaining_credits - 1 WHERE id = $1`, wCardID); err != nil {
				return model.CancelBookingResponse{}, err
			}
			if _, err := tx.Exec(ctx, `UPDATE bookings SET status = 'CONFIRMED', waitlist_position = 0, updated_at = $2 WHERE id = $1`, wBookingID, ts); err != nil {
				return model.CancelBookingResponse{}, err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM waitlist_entries WHERE booking_id = $1`, wBookingID); err != nil {
				return model.CancelBookingResponse{}, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO promotion_events (booking_id, class_id, member_id, dispatched, created_at) VALUES ($1,$2,$3,false,$4)`,
				wBookingID, b.ClassID, wMemberID, ts); err != nil {
				return model.CancelBookingResponse{}, err
			}
			promotedID = wBookingID
			promotedMember = wMemberID
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return model.CancelBookingResponse{}, err
		}
	}

	return model.CancelBookingResponse{
		Booking:          b,
		PenaltyApplied:   penaltyApplied,
		CreditRefunded:   creditRefunded,
		PromotedBooking:  promotedID,
		PromotedMemberID: promotedMember,
	}, tx.Commit(ctx)
}

func (p *PostgresStore) DispatchPendingPromotions(ctx context.Context) (int, error) {
	tag, err := p.pool.Exec(ctx, `UPDATE promotion_events SET dispatched = TRUE WHERE dispatched = FALSE`)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
