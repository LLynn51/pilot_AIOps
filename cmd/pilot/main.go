package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"pilot/internal/httpapi"
)

func main() {
	address := flag.String("address", ":8080", "HTTP listen address")
	flag.Parse()

	server := &http.Server{
		Addr:              *address,
		Handler:           httpapi.NewRouter(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	shutdownCtx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	go func() {
		slog.Info("Pilot API started", "address", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Error("Pilot API stopped unexpectedly", "error", err)
			stop()
		}
	}()

	<-shutdownCtx.Done()

	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(stopCtx); err != nil {
		slog.Error("Pilot API shutdown failed", "error", err)
		os.Exit(1)
	}

	slog.Info("Pilot API stopped")
}
