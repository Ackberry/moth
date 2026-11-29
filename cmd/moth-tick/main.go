package main

import (
	"context"
	"log"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Ackberry/moth/internal/scheduler"
)

func main() {
	logger := log.New(os.Stdout, "", log.LstdFlags|log.LUTC)
	expiry, err := time.Parse(time.RFC3339, os.Getenv("MOTH_TICK_EXPIRES_AT"))
	if err != nil {
		logger.Fatal("MOTH_TICK_EXPIRES_AT must be a fixed RFC3339 timestamp")
	}
	if !time.Now().Before(expiry) {
		logger.Print("trial expired")
		return
	}
	endpoint, err := url.Parse(os.Getenv("MOTH_BASE_URL"))
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" ||
		endpoint.Fragment != "" || (endpoint.Path != "" && endpoint.Path != "/") {
		logger.Fatal("MOTH_BASE_URL must be an HTTPS origin")
	}
	endpoint.Path = "/tick"
	secret := os.Getenv("MOTH_TICK_SECRET")
	if secret == "" {
		logger.Fatal("MOTH_TICK_SECRET is required")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := scheduler.New(endpoint.String(), secret, logger)
	logger.Printf("trial scheduler started expiry=%s", expiry.UTC().Format(time.RFC3339))
	s.Run(ctx, expiry)
	if !time.Now().Before(expiry) {
		logger.Print("trial expired")
	}
}
