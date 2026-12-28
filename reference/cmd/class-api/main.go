package main

import (
	"log"
	"net/http"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/httpapi"
)

func main() {
	cfg := config.Load()
	log.Printf("class-api listening on %s -> booking=%s worker=%s cutoff=%dm", cfg.ClassAPIAddr, cfg.BookingServiceURL, cfg.WaitlistWorkerURL, cfg.CancelCutoffMinutes)
	if err := http.ListenAndServe(cfg.ClassAPIAddr, httpapi.NewClassAPIRouter(cfg)); err != nil {
		log.Fatal(err)
	}
}
