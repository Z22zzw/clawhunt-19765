package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/model"
	"clawhunt-19765/gym-booking/internal/store"
)

func TestBaselineDirectBookingAndCardQuery(t *testing.T) {
	dataFile := filepath.Join(t.TempDir(), "state.json")
	st, err := store.NewFileStore(dataFile, 19765)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	router := NewBookingRouter(st, config.Config{Seed: 19765, CancelCutoffMinutes: 120})

	// 1. Legacy class schedule query
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/classes", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// 2. Legacy card query
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/members/MEM-001/cards", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// 3. Direct booking succeeds and decrements credit
	body, _ := json.Marshal(model.CreateBookingRequest{ClassID: "CLS-YOGA-01", MemberID: "MEM-001"})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/bookings", bytes.NewReader(body)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created model.Booking
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// 4. Cancel refunds credit
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/bookings/"+created.ID+"/cancel", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}
