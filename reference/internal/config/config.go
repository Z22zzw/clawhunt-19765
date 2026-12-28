package config

import (
	"os"
	"strconv"
)

type Config struct {
	StorageBackend      string
	DatabaseURL         string
	DataFile            string
	ClassAPIAddr        string
	BookingServiceAddr  string
	WaitlistWorkerAddr  string
	BookingServiceURL   string
	WaitlistWorkerURL   string
	CancelCutoffMinutes int
	WorkerPollMs        int
	Seed                int64
	EnableTestClock     bool
}

func Load() Config {
	return Config{
		StorageBackend:      getEnv("STORAGE_BACKEND", "file"),
		DatabaseURL:         getEnv("DATABASE_URL", ""),
		DataFile:            getEnv("DATA_FILE", "./data/gym_state.json"),
		ClassAPIAddr:        getEnv("CLASS_API_ADDR", ":8080"),
		BookingServiceAddr:  getEnv("BOOKING_SERVICE_ADDR", ":8081"),
		WaitlistWorkerAddr:  getEnv("WAITLIST_WORKER_ADDR", ":8082"),
		BookingServiceURL:   getEnv("BOOKING_SERVICE_URL", "http://127.0.0.1:8081"),
		WaitlistWorkerURL:   getEnv("WAITLIST_WORKER_URL", "http://127.0.0.1:8082"),
		CancelCutoffMinutes: getEnvInt("CANCEL_CUTOFF_MINUTES", 120),
		WorkerPollMs:        getEnvInt("WORKER_POLL_MS", 300),
		Seed:                int64(getEnvInt("SEED", 19765)),
		EnableTestClock:     getEnv("ENABLE_TEST_CLOCK", "true") == "true",
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
