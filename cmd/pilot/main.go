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
	"pilot/internal/memory"
	"pilot/pkg/envloader"
	redisclient "pilot/pkg/redis"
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
	startupCtx, startupCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer startupCancel()

	redisClient, err := redisclient.New(startupCtx, cfg.Redis)
	if err != nil {
		slog.Error("initialize redis", "error", err)
		os.Exit(1)
	}
	defer func() {
		if closeErr := redisClient.Close(); closeErr != nil {
			slog.Warn("close redis", "error", closeErr)
		}
	}()

	db, err := memory.OpenDB(startupCtx, cfg.Database)
	if err != nil {
		slog.Error("initialize mysql", "error", err)
		os.Exit(1)
	}
	defer func() {
		if closeErr := memory.CloseDB(db); closeErr != nil {
			slog.Warn("close mysql", "error", closeErr)
		}
	}()

	chatModel, err := models.NewChatModel(context.Background(), cfg.LLM.MainModel)
	if err != nil {
		slog.Error("initialize chat model", "error", err)
		os.Exit(1)
	}
	shortTerm := memory.NewShortTermMemory(redisClient, cfg.Redis.Memory)
	history := memory.NewConversationHistoryManager(db)
	chatController := controller.NewChatController(
		chatModel,
		shortTerm,
		history,
		time.Duration(cfg.Agent.TimeoutSeconds)*time.Second,
	)
	healthChecker := health.NewChecker("pilot-api",
		health.Dependency{Name: "redis", Check: redisClient.Ping},
		health.Dependency{Name: "mysql", Check: func(ctx context.Context) error { return memory.PingDB(ctx, db) }},
	)
	server := &http.Server{
		Addr: cfg.Server.Address,
		Handler: httpapi.NewRouter(healthChecker, httpapi.ChatRoutes{
			Chat: chatController.Chat, GetHistory: chatController.GetHistory, ClearHistory: chatController.ClearHistory,
		}),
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
