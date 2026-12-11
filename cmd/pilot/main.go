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

	"pilot/internal/ai/models"
	"pilot/internal/config"
	"pilot/internal/controller"
	"pilot/internal/health"
	"pilot/internal/httpapi"
	"pilot/pkg/envloader"
)

func main() {
	configPath := flag.String("config", "", "configuration file path")
	flag.Parse()

	if err := envloader.Load(); err != nil {
		slog.Error("load .env", "error", err)
		os.Exit(1)
	}
	cfg, err := config.Load(config.ResolvePath(*configPath))
	if err != nil {
		slog.Error("load configuration", "error", err)
		os.Exit(1)
	}

	chatModel, err := models.NewChatModel(context.Background(), cfg.LLM.MainModel)
	if err != nil {
		slog.Error("initialize chat model", "error", err)
		os.Exit(1)
	}
	chatController := controller.NewChatController(
		chatModel,
		time.Duration(cfg.Agent.TimeoutSeconds)*time.Second,
	)
	healthChecker := health.NewChecker("pilot-api")
	server := &http.Server{
		Addr:              cfg.Server.Address,
		Handler:           httpapi.NewRouter(healthChecker, chatController.Chat),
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
