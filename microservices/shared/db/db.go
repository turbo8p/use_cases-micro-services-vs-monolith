package db

import (
	"database/sql"
	"fmt"
	"os"
	"strconv"
	"time"

	_ "github.com/lib/pq"
)

func New() (*sql.DB, error) {
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=disable",
		getenv("DB_HOST", "localhost"),
		getenv("DB_PORT", "5432"),
		getenv("DB_USER", "demo"),
		getenv("DB_PASSWORD", "demo"),
		getenv("DB_NAME", "commerce"),
	)

	database, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}

	maxOpen, _ := strconv.Atoi(getenv("DB_MAX_OPEN_CONNS", "10"))
	maxIdle, _ := strconv.Atoi(getenv("DB_MAX_IDLE_CONNS", "5"))
	database.SetMaxOpenConns(maxOpen)
	database.SetMaxIdleConns(maxIdle)
	database.SetConnMaxLifetime(5 * time.Minute)
	database.SetConnMaxIdleTime(2 * time.Minute)

	if err := database.Ping(); err != nil {
		return nil, fmt.Errorf("db ping: %w", err)
	}
	return database, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
