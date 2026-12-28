package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"clawhunt-19765/gym-booking/internal/config"
)

func main() {
	cfg := config.Load()
	var dispatchedTotal atomic.Int64
	client := &http.Client{Timeout: 3 * time.Second}
	dispatchURL := strings.TrimRight(cfg.BookingServiceURL, "/") + "/internal/dispatch-promotions"

	go func() {
		ticker := time.NewTicker(time.Duration(cfg.WorkerPollMs) * time.Millisecond)
		defer ticker.Stop()
		for range ticker.C {
			resp, err := client.Post(dispatchURL, "application/json", nil)
			if err != nil {
				continue
			}
			var payload struct {
				Dispatched int64 `json:"dispatched"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&payload)
			resp.Body.Close()
			if payload.Dispatched > 0 {
				dispatchedTotal.Add(payload.Dispatched)
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":           "ok",
			"service":          "waitlist-worker",
			"dispatched_total": dispatchedTotal.Load(),
		})
	})

	log.Printf("waitlist-worker listening on %s poll=%dms target=%s", cfg.WaitlistWorkerAddr, cfg.WorkerPollMs, dispatchURL)
	if err := http.ListenAndServe(cfg.WaitlistWorkerAddr, mux); err != nil {
		log.Fatal(err)
	}
}
