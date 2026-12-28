package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/model"
	"clawhunt-19765/gym-booking/internal/store"
	"github.com/go-chi/chi/v5"
)

func NewBookingRouter(st store.Store, cfg config.Config) http.Handler {
	r := chi.NewRouter()

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := st.Ping(r.Context()); err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "degraded", "service": "booking-service", "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "ok",
			"service": "booking-service",
			"storage": st.BackendName(),
		})
	})

	r.Post("/internal/reset", func(w http.ResponseWriter, r *http.Request) {
		if err := st.Reset(r.Context(), cfg.Seed, time.Now().UTC()); err != nil {
			writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "RESET_FAILED", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "reset", "seed": cfg.Seed})
	})

	r.Get("/api/v1/classes", func(w http.ResponseWriter, r *http.Request) {
		classes, err := st.ListClasses(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "INTERNAL_ERROR", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"classes": classes})
	})

	r.Get("/api/v1/classes/{classID}", func(w http.ResponseWriter, r *http.Request) {
		cls, err := st.GetClass(r.Context(), chi.URLParam(r, "classID"))
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, model.ErrorResponse{Code: "NOT_FOUND", Message: "class not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "INTERNAL_ERROR", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, cls)
	})

	r.Get("/api/v1/members/{memberID}/cards", func(w http.ResponseWriter, r *http.Request) {
		m, cards, err := st.GetMemberCards(r.Context(), chi.URLParam(r, "memberID"))
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, model.ErrorResponse{Code: "NOT_FOUND", Message: "member not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "INTERNAL_ERROR", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"member_id":   m.ID,
			"member_name": m.Name,
			"cards":       cards,
		})
	})

	r.Get("/api/v1/members/{memberID}/bookings", func(w http.ResponseWriter, r *http.Request) {
		bookings, err := st.GetMemberBookings(r.Context(), chi.URLParam(r, "memberID"))
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, model.ErrorResponse{Code: "NOT_FOUND", Message: "member not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "INTERNAL_ERROR", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"bookings": bookings})
	})

	r.Get("/api/v1/bookings/{bookingID}", func(w http.ResponseWriter, r *http.Request) {
		b, err := st.GetBooking(r.Context(), chi.URLParam(r, "bookingID"))
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusNotFound, model.ErrorResponse{Code: "NOT_FOUND", Message: "booking not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "INTERNAL_ERROR", Message: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, b)
	})

	r.Post("/api/v1/bookings", func(w http.ResponseWriter, r *http.Request) {
		var req model.CreateBookingRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, model.ErrorResponse{Code: "BAD_REQUEST", Message: "invalid json"})
			return
		}
		b, err := st.CreateBooking(r.Context(), req, time.Now().UTC())
		if err != nil {
			mapStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, b)
	})

	r.Post("/api/v1/bookings/{bookingID}/cancel", func(w http.ResponseWriter, r *http.Request) {
		var req model.CancelBookingRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		res, err := st.CancelBooking(r.Context(), chi.URLParam(r, "bookingID"), req, time.Now().UTC())
		if err != nil {
			mapStoreError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
	})

	return r
}

func mapStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeJSON(w, http.StatusNotFound, model.ErrorResponse{Code: "NOT_FOUND", Message: err.Error()})
	case errors.Is(err, store.ErrClassFull):
		writeJSON(w, http.StatusConflict, model.ErrorResponse{Code: "CLASS_FULL", Message: "class is full"})
	case errors.Is(err, store.ErrAlreadyBooked):
		writeJSON(w, http.StatusConflict, model.ErrorResponse{Code: "ALREADY_BOOKED", Message: "member already booked"})
	case errors.Is(err, store.ErrAlreadyCancelled):
		writeJSON(w, http.StatusConflict, model.ErrorResponse{Code: "ALREADY_CANCELLED", Message: "booking already cancelled"})
	case errors.Is(err, store.ErrInsufficientCredits):
		writeJSON(w, http.StatusConflict, model.ErrorResponse{Code: "INSUFFICIENT_CREDITS", Message: "insufficient card credits"})
	default:
		writeJSON(w, http.StatusInternalServerError, model.ErrorResponse{Code: "INTERNAL_ERROR", Message: err.Error()})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
