package httpapi

import (
	"io"
	"net/http"
	"strings"
	"time"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/model"
	"github.com/go-chi/chi/v5"
)

func NewClassAPIRouter(cfg config.Config) http.Handler {
	r := chi.NewRouter()
	client := &http.Client{Timeout: 5 * time.Second}

	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		bookingOK := probeHealth(client, cfg.BookingServiceURL+"/healthz")
		workerOK := probeHealth(client, cfg.WaitlistWorkerURL+"/healthz")
		status := http.StatusOK
		overall := "ok"
		if !bookingOK || !workerOK {
			status = http.StatusServiceUnavailable
			overall = "degraded"
		}
		writeJSON(w, status, map[string]any{
			"status":  overall,
			"service": "class-api",
			"dependencies": map[string]string{
				"booking_service": boolStatus(bookingOK),
				"waitlist_worker": boolStatus(workerOK),
			},
			"cutoff_minutes": cfg.CancelCutoffMinutes,
			"seed":           cfg.Seed,
		})
	})

	proxy := func(w http.ResponseWriter, r *http.Request) {
		target := strings.TrimRight(cfg.BookingServiceURL, "/") + r.URL.RequestURI()
		req, err := http.NewRequestWithContext(r.Context(), r.Method, target, r.Body)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, model.ErrorResponse{Code: "UPSTREAM_ERROR", Message: err.Error()})
			return
		}
		for k, vals := range r.Header {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, model.ErrorResponse{Code: "UPSTREAM_UNAVAILABLE", Message: err.Error()})
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}

	r.HandleFunc("/api/*", proxy)
	r.HandleFunc("/internal/*", proxy)
	return r
}

func probeHealth(c *http.Client, url string) bool {
	resp, err := c.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func boolStatus(ok bool) string {
	if ok {
		return "ok"
	}
	return "down"
}
