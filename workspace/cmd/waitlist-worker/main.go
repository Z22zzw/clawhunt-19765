package main

import (
	"encoding/json"
	"log"
	"net/http"

	"clawhunt-19765/gym-booking/internal/config"
)

func main() {
	cfg := config.Load()
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":  "ok",
			"service": "waitlist-worker",
			"mode":    "baseline-noop",
		})
	})
	log.Printf("waitlist-worker (baseline) listening on %s", cfg.WaitlistWorkerAddr)
	if err := http.ListenAndServe(cfg.WaitlistWorkerAddr, mux); err != nil {
		log.Fatal(err)
	}
}
