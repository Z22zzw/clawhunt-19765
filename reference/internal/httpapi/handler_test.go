package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/model"
	"clawhunt-19765/gym-booking/internal/store"
)

func newTestRouter(t *testing.T, cutoffMinutes int) (http.Handler, string) {
	t.Helper()
	dataFile := filepath.Join(t.TempDir(), "state.json")
	st, err := store.NewFileStore(dataFile, 19765)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	cfg := config.Config{
		Seed:                19765,
		CancelCutoffMinutes: cutoffMinutes,
		EnableTestClock:     true,
	}
	return NewBookingRouter(st, cfg), dataFile
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestWaitlistFIFOPromotionAndPersistence(t *testing.T) {
	h, dataFile := newTestRouter(t, 120)

	// CLS-YOGA-01 has capacity 2
	var b1, b2, w1, w2 model.Booking
	for idx, dst := range []*model.Booking{&b1, &b2, &w1, &w2} {
		rec := doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{
			ClassID:  "CLS-YOGA-01",
			MemberID: fmt.Sprintf("MEM-%03d", idx+1),
		}, nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("member %d expected 201, got %d: %s", idx+1, rec.Code, rec.Body.String())
		}
		_ = json.Unmarshal(rec.Body.Bytes(), dst)
	}
	if b1.Status != model.StatusConfirmed || b2.Status != model.StatusConfirmed {
		t.Fatalf("expected first 2 CONFIRMED, got %s, %s", b1.Status, b2.Status)
	}
	if w1.Status != model.StatusWaitlisted || w2.Status != model.StatusWaitlisted {
		t.Fatalf("expected next 2 WAITLISTED, got %s, %s", w1.Status, w2.Status)
	}
	if w1.WaitlistPosition >= w2.WaitlistPosition {
		t.Fatalf("expected FIFO positions w1 < w2, got %d >= %d", w1.WaitlistPosition, w2.WaitlistPosition)
	}

	// Simulate restart by reloading FileStore from disk
	st2, err := store.NewFileStore(dataFile, 19765)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	h2 := NewBookingRouter(st2, config.Config{Seed: 19765, CancelCutoffMinutes: 120, EnableTestClock: true})

	// Cancel b1 -> w1 MUST be promoted first (FIFO)
	rec := doJSON(t, h2, http.MethodPost, "/api/v1/bookings/"+b1.ID+"/cancel", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var cancelRes model.CancelBookingResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &cancelRes)
	if cancelRes.PromotedBooking != w1.ID || cancelRes.PromotedMemberID != "MEM-003" {
		t.Fatalf("expected FIFO promotion of %s (MEM-003), got %+v", w1.ID, cancelRes)
	}
	if cancelRes.CreditRefunded != 1 || cancelRes.PenaltyApplied {
		t.Fatalf("expected free cancel refund=1, got %+v", cancelRes)
	}
}

func TestTimeSlotOverlapConflictAndAdjacentAllowed(t *testing.T) {
	h, _ := newTestRouter(t, 120)

	// Book CLS-YOGA-01 (+240m..+300m)
	rec := doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{
		ClassID: "CLS-YOGA-01", MemberID: "MEM-005",
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", rec.Code)
	}

	// Overlap CLS-OVERLAP-01 (+270m..+330m) -> MUST return 409
	rec = doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{
		ClassID: "CLS-OVERLAP-01", MemberID: "MEM-005",
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 overlap conflict, got %d: %s", rec.Code, rec.Body.String())
	}

	// Adjacent CLS-ADJACENT-01 (+300m..+360m) -> MUST succeed 201
	rec = doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{
		ClassID: "CLS-ADJACENT-01", MemberID: "MEM-005",
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for adjacent non-overlapping class, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestCutoffWindowBoundaryAndPenalty(t *testing.T) {
	h, _ := newTestRouter(t, 120)

	// Fetch CLS-BOUNDARY-01 start_time
	clsRec := doJSON(t, h, http.MethodGet, "/api/v1/classes/CLS-BOUNDARY-01", nil, nil)
	var cls model.GroupClass
	_ = json.Unmarshal(clsRec.Body.Bytes(), &cls)

	// Book 2 members
	var b1, b2 model.Booking
	rec1 := doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{ClassID: cls.ID, MemberID: "MEM-006"}, nil)
	_ = json.Unmarshal(rec1.Body.Bytes(), &b1)
	rec2 := doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{ClassID: cls.ID, MemberID: "MEM-007"}, nil)
	_ = json.Unmarshal(rec2.Body.Bytes(), &b2)

	// Exact boundary (start - 120m00s) -> free cancel allowed
	atBoundary := cls.StartTime.Add(-120 * time.Minute).Format(time.RFC3339)
	rec := doJSON(t, h, http.MethodPost, "/api/v1/bookings/"+b1.ID+"/cancel", nil, map[string]string{"X-Test-Now": atBoundary})
	if rec.Code != http.StatusOK {
		t.Fatalf("at exact 120m boundary expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 1 second inside window (start - 119m59s) -> normal cancel locked 409
	insideWindow := cls.StartTime.Add(-120*time.Minute + time.Second).Format(time.RFC3339)
	rec = doJSON(t, h, http.MethodPost, "/api/v1/bookings/"+b2.ID+"/cancel", nil, map[string]string{"X-Test-Now": insideWindow})
	if rec.Code != http.StatusConflict {
		t.Fatalf("at 119m59s expected 409 lock, got %d: %s", rec.Code, rec.Body.String())
	}

	// With force_penalty=true -> 200 LATE_CANCELLED and 0 credit refunded (credit remains deducted)
	rec = doJSON(t, h, http.MethodPost, "/api/v1/bookings/"+b2.ID+"/cancel", model.CancelBookingRequest{ForcePenalty: true}, map[string]string{"X-Test-Now": insideWindow})
	if rec.Code != http.StatusOK {
		t.Fatalf("force_penalty expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var res model.CancelBookingResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Booking.Status != model.StatusLateCancelled || !res.PenaltyApplied || res.CreditRefunded != 0 {
		t.Fatalf("expected LATE_CANCELLED with penalty, got %+v", res)
	}
}

func TestConcurrency30MembersFor3Seats(t *testing.T) {
	h, _ := newTestRouter(t, 120)

	var wg sync.WaitGroup
	results := make(chan model.Booking, 30)
	for i := 11; i <= 40; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			rec := doJSON(t, h, http.MethodPost, "/api/v1/bookings", model.CreateBookingRequest{
				ClassID:  "CLS-RACE-01",
				MemberID: fmt.Sprintf("MEM-%03d", id),
			}, nil)
			if rec.Code != http.StatusCreated {
				t.Errorf("member %d got status %d: %s", id, rec.Code, rec.Body.String())
				return
			}
			var b model.Booking
			_ = json.Unmarshal(rec.Body.Bytes(), &b)
			results <- b
		}(i)
	}
	wg.Wait()
	close(results)

	confirmed, waitlisted := 0, 0
	for b := range results {
		switch b.Status {
		case model.StatusConfirmed:
			confirmed++
		case model.StatusWaitlisted:
			waitlisted++
		}
	}
	if confirmed != 3 || waitlisted != 27 {
		t.Fatalf("expected exact 3 confirmed + 27 waitlisted, got confirmed=%d waitlisted=%d", confirmed, waitlisted)
	}
}
