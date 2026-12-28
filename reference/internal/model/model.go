package model

import "time"

type BookingStatus string

const (
	StatusConfirmed     BookingStatus = "CONFIRMED"
	StatusWaitlisted    BookingStatus = "WAITLISTED"
	StatusCancelled     BookingStatus = "CANCELLED"
	StatusLateCancelled BookingStatus = "LATE_CANCELLED"
)

type Member struct {
	ID   string `json:"member_id"`
	Name string `json:"member_name"`
}

type MembershipCard struct {
	CardID           string `json:"card_id"`
	MemberID         string `json:"member_id"`
	PlanName         string `json:"plan_name"`
	TotalCredits     int    `json:"total_credits"`
	RemainingCredits int    `json:"remaining_credits"`
	Status           string `json:"status"`
}

type GroupClass struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Instructor     string    `json:"instructor"`
	Studio         string    `json:"studio"`
	StartTime      time.Time `json:"start_time"`
	EndTime        time.Time `json:"end_time"`
	Capacity       int       `json:"capacity"`
	ConfirmedCount int       `json:"confirmed_count"`
	WaitlistCount  int       `json:"waitlist_count"`
	AvailableSeats int       `json:"available_seats"`
}

type Booking struct {
	ID               string        `json:"id"`
	ClassID          string        `json:"class_id"`
	MemberID         string        `json:"member_id"`
	CardID           string        `json:"card_id"`
	Status           BookingStatus `json:"status"`
	WaitlistPosition int           `json:"waitlist_position"`
	PenaltyApplied   bool          `json:"penalty_applied"`
	CreatedAt        time.Time     `json:"created_at"`
	UpdatedAt        time.Time     `json:"updated_at"`
}

type WaitlistEntry struct {
	BookingID string    `json:"booking_id"`
	ClassID   string    `json:"class_id"`
	MemberID  string    `json:"member_id"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"created_at"`
}

type PromotionEvent struct {
	ID         int64     `json:"id"`
	BookingID  string    `json:"booking_id"`
	ClassID    string    `json:"class_id"`
	MemberID   string    `json:"member_id"`
	Dispatched bool      `json:"dispatched"`
	CreatedAt  time.Time `json:"created_at"`
}

type CreateBookingRequest struct {
	ClassID  string `json:"class_id"`
	MemberID string `json:"member_id"`
	CardID   string `json:"card_id,omitempty"`
}

type CancelBookingRequest struct {
	ForcePenalty bool `json:"force_penalty,omitempty"`
}

type CancelBookingResponse struct {
	Booking          Booking `json:"booking"`
	PenaltyApplied   bool    `json:"penalty_applied"`
	CreditRefunded   int     `json:"credit_refunded"`
	PromotedBooking  string  `json:"promoted_booking_id,omitempty"`
	PromotedMemberID string  `json:"promoted_member_id,omitempty"`
}

type ErrorResponse struct {
	Code           string `json:"code"`
	Message        string `json:"message"`
	CutoffMinutes  int    `json:"cutoff_minutes,omitempty"`
	PenaltyCredits int    `json:"penalty_credits,omitempty"`
}
