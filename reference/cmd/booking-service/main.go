package main

import (
	"context"
	"log"
	"net/http"

	"clawhunt-19765/gym-booking/internal/config"
	"clawhunt-19765/gym-booking/internal/httpapi"
	"clawhunt-19765/gym-booking/internal/store"
)

func main() {
	cfg := config.Load()
	var (
		st  store.Store
		err error
	)
	if cfg.StorageBackend == "postgres" && cfg.DatabaseURL != "" {
		st, err = store.NewPostgresStore(context.Background(), cfg.DatabaseURL)
	} else {
		st, err = store.NewFileStore(cfg.DataFile, cfg.Seed)
	}
	if err != nil {
		log.Fatalf("init store failed: %v", err)
	}
	defer st.Close()

	log.Printf("booking-service listening on %s storage=%s cutoff=%dm", cfg.BookingServiceAddr, st.BackendName(), cfg.CancelCutoffMinutes)
	if err := http.ListenAndServe(cfg.BookingServiceAddr, httpapi.NewBookingRouter(st, cfg)); err != nil {
		log.Fatal(err)
	}
}
