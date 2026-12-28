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
	ErrClassFull           = errors.New("CLASS_FULL")
	ErrAlreadyBooked       = errors.New("ALREADY_BOOKED")
	ErrAlreadyCancelled    = errors.New("ALREADY_CANCELLED")
	ErrInsufficientCredits = errors.New("INSUFFICIENT_CREDITS")
)

type Store interface {
	BackendName() string
	Ping(ctx context.Context) error
	Reset(ctx context.Context, seed int64, anchor time.Time) error
	ListClasses(ctx context.Context) ([]model.GroupClass, error)
	GetClass(ctx context.Context, classID string) (model.GroupClass, error)
	GetMemberCards(ctx context.Context, memberID string) (model.Member, []model.MembershipCard, error)
	GetMemberBookings(ctx context.Context, memberID string) ([]model.Booking, error)
	GetBooking(ctx context.Context, bookingID string) (model.Booking, error)
	CreateBooking(ctx context.Context, req model.CreateBookingRequest, now time.Time) (model.Booking, error)
	CancelBooking(ctx context.Context, bookingID string, req model.CancelBookingRequest, now time.Time) (model.CancelBookingResponse, error)
	Close()
}

type stateSnapshot struct {
	Seed     int64                            `json:"seed"`
	Seq      int64                            `json:"seq"`
	Members  map[string]model.Member          `json:"members"`
	Cards    map[string]model.MembershipCard  `json:"cards"`
	Classes  map[string]model.GroupClass      `json:"classes"`
	Bookings map[string]model.Booking         `json:"bookings"`
}

func buildSeedSnapshot(seed int64, anchor time.Time) stateSnapshot {
	base := anchor.UTC().Truncate(time.Second)
	snap := stateSnapshot{
		Seed:     seed,
		Seq:      0,
		Members:  make(map[string]model.Member, 40),
		Cards:    make(map[string]model.MembershipCard, 40),
		Classes:  make(map[string]model.GroupClass, 6),
		Bookings: make(map[string]model.Booking),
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

// FileStore is a file-backed JSON persistent store for local verification without Docker.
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
			return fs, nil
		}
	}
	if err := fs.Reset(context.Background(), seed, time.Now().UTC()); err != nil {
		return nil, err
	}
	return fs, nil
}

func (s *FileStore) BackendName() string { return "file" }
func (s *FileStore) Ping(context.Context) error { return nil }
func (s *FileStore) Close() {}

func (s *FileStore) persistLocked() error {
	raw, err := json.MarshalIndent(s.snap, "", "  ")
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
	c.ConfirmedCount = confirmed
	c.WaitlistCount = 0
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

// CreateBooking (BASELINE): direct booking only — rejects when full, no waitlist, no overlap check.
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
	confirmed := 0
	for _, b := range s.snap.Bookings {
		if b.ClassID == req.ClassID && b.Status == model.StatusConfirmed {
			if b.MemberID == req.MemberID {
				return model.Booking{}, ErrAlreadyBooked
			}
			confirmed++
		}
	}
	if confirmed >= cls.Capacity {
		return model.Booking{}, ErrClassFull
	}

	s.snap.Seq++
	booking := model.Booking{
		ID:        fmt.Sprintf("BK-%05d", s.snap.Seq),
		ClassID:   req.ClassID,
		MemberID:  req.MemberID,
		CardID:    card.CardID,
		Status:    model.StatusConfirmed,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}
	card.RemainingCredits--
	s.snap.Cards[card.CardID] = card
	s.snap.Bookings[booking.ID] = booking
	if err := s.persistLocked(); err != nil {
		return model.Booking{}, err
	}
	return booking, nil
}

// CancelBooking (BASELINE): always cancels and refunds 1 credit; no cutoff lock and no waitlist promotion.
func (s *FileStore) CancelBooking(_ context.Context, bookingID string, _ model.CancelBookingRequest, now time.Time) (model.CancelBookingResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	b, ok := s.snap.Bookings[bookingID]
	if !ok {
		return model.CancelBookingResponse{}, ErrNotFound
	}
	if b.Status == model.StatusCancelled {
		return model.CancelBookingResponse{}, ErrAlreadyCancelled
	}
	b.Status = model.StatusCancelled
	b.UpdatedAt = now.UTC()
	s.snap.Bookings[b.ID] = b

	if card, ok := s.snap.Cards[b.CardID]; ok {
		card.RemainingCredits++
		s.snap.Cards[b.CardID] = card
	}
	if err := s.persistLocked(); err != nil {
		return model.CancelBookingResponse{}, err
	}
	return model.CancelBookingResponse{
		Booking:        b,
		PenaltyApplied: false,
		CreditRefunded: 1,
	}, nil
}

// PostgresStore implements baseline persistence over PostgreSQL 16 via pgx/v5.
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

func (p *PostgresStore) BackendName() string { return "postgres" }
func (p *PostgresStore) Ping(ctx context.Context) error { return p.pool.Ping(ctx) }
func (p *PostgresStore) Close() { p.pool.Close() }

func (p *PostgresStore) Reset(ctx context.Context, seed int64, anchor time.Time) error {
	snap := buildSeedSnapshot(seed, anchor)
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `TRUNCATE bookings, membership_cards, group_classes, members CASCADE`); err != nil {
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
		       COUNT(b.id) FILTER (WHERE b.status = 'CONFIRMED') AS confirmed_count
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
		if err := rows.Scan(&c.ID, &c.Title, &c.Instructor, &c.Studio, &c.StartTime, &c.EndTime, &c.Capacity, &c.ConfirmedCount); err != nil {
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
		       COUNT(b.id) FILTER (WHERE b.status = 'CONFIRMED') AS confirmed_count
		FROM group_classes c
		LEFT JOIN bookings b ON b.class_id = c.id
		WHERE c.id = $1
		GROUP BY c.id`, classID).Scan(&c.ID, &c.Title, &c.Instructor, &c.Studio, &c.StartTime, &c.EndTime, &c.Capacity, &c.ConfirmedCount)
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
	rows, err := p.pool.Query(ctx, `SELECT id, class_id, member_id, card_id, status, created_at, updated_at FROM bookings WHERE member_id = $1 ORDER BY created_at`, memberID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Booking
	for rows.Next() {
		var b model.Booking
		if err := rows.Scan(&b.ID, &b.ClassID, &b.MemberID, &b.CardID, &b.Status, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (p *PostgresStore) GetBooking(ctx context.Context, bookingID string) (model.Booking, error) {
	var b model.Booking
	err := p.pool.QueryRow(ctx, `SELECT id, class_id, member_id, card_id, status, created_at, updated_at FROM bookings WHERE id = $1`, bookingID).
		Scan(&b.ID, &b.ClassID, &b.MemberID, &b.CardID, &b.Status, &b.CreatedAt, &b.UpdatedAt)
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

	var capacity int
	if err := tx.QueryRow(ctx, `SELECT capacity FROM group_classes WHERE id = $1 FOR UPDATE`, req.ClassID).Scan(&capacity); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.Booking{}, ErrNotFound
		}
		return model.Booking{}, err
	}
	var confirmed int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM bookings WHERE class_id = $1 AND status = 'CONFIRMED'`, req.ClassID).Scan(&confirmed); err != nil {
		return model.Booking{}, err
	}
	if confirmed >= capacity {
		return model.Booking{}, ErrClassFull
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
	bookingID := fmt.Sprintf("BK-%d", now.UnixNano())
	b := model.Booking{
		ID:        bookingID,
		ClassID:   req.ClassID,
		MemberID:  req.MemberID,
		CardID:    cardID,
		Status:    model.StatusConfirmed,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}
	if _, err := tx.Exec(ctx, `UPDATE membership_cards SET remaining_credits = remaining_credits - 1 WHERE id = $1`, cardID); err != nil {
		return model.Booking{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO bookings (id, class_id, member_id, card_id, status, created_at, updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		b.ID, b.ClassID, b.MemberID, b.CardID, b.Status, b.CreatedAt, b.UpdatedAt); err != nil {
		return model.Booking{}, err
	}
	return b, tx.Commit(ctx)
}

func (p *PostgresStore) CancelBooking(ctx context.Context, bookingID string, _ model.CancelBookingRequest, now time.Time) (model.CancelBookingResponse, error) {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return model.CancelBookingResponse{}, err
	}
	defer tx.Rollback(ctx)
	var b model.Booking
	if err := tx.QueryRow(ctx, `SELECT id, class_id, member_id, card_id, status, created_at, updated_at FROM bookings WHERE id = $1 FOR UPDATE`, bookingID).
		Scan(&b.ID, &b.ClassID, &b.MemberID, &b.CardID, &b.Status, &b.CreatedAt, &b.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return model.CancelBookingResponse{}, ErrNotFound
		}
		return model.CancelBookingResponse{}, err
	}
	if b.Status == model.StatusCancelled {
		return model.CancelBookingResponse{}, ErrAlreadyCancelled
	}
	b.Status = model.StatusCancelled
	b.UpdatedAt = now.UTC()
	if _, err := tx.Exec(ctx, `UPDATE bookings SET status = 'CANCELLED', updated_at = $2 WHERE id = $1`, b.ID, b.UpdatedAt); err != nil {
		return model.CancelBookingResponse{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE membership_cards SET remaining_credits = remaining_credits + 1 WHERE id = $1`, b.CardID); err != nil {
		return model.CancelBookingResponse{}, err
	}
	return model.CancelBookingResponse{Booking: b, PenaltyApplied: false, CreditRefunded: 1}, tx.Commit(ctx)
}
