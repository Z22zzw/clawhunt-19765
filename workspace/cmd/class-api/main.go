package main

import (
	"log"
	"net/http"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/httpapi"
)

func main() {
	cfg := config.Load()
	log.Printf("class-api (baseline) listening on %s -> booking=%s worker=%s", cfg.ClassAPIAddr, cfg.BookingServiceURL, cfg.WaitlistWorkerURL)
	if err := http.ListenAndServe(cfg.ClassAPIAddr, httpapi.NewClassAPIRouter(cfg)); err != nil {
		log.Fatal(err)
	}
}
