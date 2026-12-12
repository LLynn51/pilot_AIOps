package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	agentcore "pilot/internal/ai/agent"
	"pilot/internal/ai/embeddings"
	"pilot/internal/ai/models"
	agenttools "pilot/internal/ai/tools"
	"pilot/internal/config"
	"pilot/internal/controller"
	"pilot/internal/health"
	"pilot/internal/httpapi"
	"pilot/internal/knowledge"
	"pilot/internal/memory"
	"pilot/internal/observability"
	"pilot/internal/prompts"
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
	catalog, err := prompts.Load(cfg.Prompts.Path)
	if err != nil {
		slog.Error("load prompt catalog", "error", err)
		os.Exit(1)
	}
	startupCtx, startupCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer startupCancel()
	telemetry, err := observability.New(startupCtx, cfg.Observability)
	if err != nil {
		slog.Error("initialize observability", "error", err)
		os.Exit(1)
	}
	telemetry.InstallEinoCallbacks()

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

	embedder, err := embeddings.NewDashScope(cfg.LLM.EmbeddingModel)
	if err != nil {
		slog.Error("initialize Eino embedding model", "error", err)
		os.Exit(1)
	}
	knowledgeStore, err := knowledge.NewStore(startupCtx, cfg.Elasticsearch, embedder, cfg.LLM.EmbeddingModel.Dimensions, cfg.RAG)
	if err != nil {
		slog.Error("initialize Elasticsearch knowledge store", "error", err)
		os.Exit(1)
	}
	embedder.SetObserver(telemetry)
	knowledgeStore.SetObserver(telemetry)
	logStore, err := observability.NewLogStore(startupCtx, cfg.Elasticsearch, cfg.Observability)
	if err != nil {
		slog.Error("initialize Elasticsearch runtime log store", "error", err)
		os.Exit(1)
	}

	chatModel, err := models.NewChatModel(context.Background(), cfg.LLM.MainModel)
	if err != nil {
		slog.Error("initialize chat model", "error", err)
		os.Exit(1)
	}
	shortTerm := memory.NewShortTermMemory(redisClient, cfg.Redis.Memory)
	chatModel.SetSystemPrompt(catalog.ModelSystem)
	knowledgeStore.SetReranker(knowledge.ModelReranker{Provider: chatModel, SystemPrompt: catalog.RerankerSystem, Timeout: time.Duration(cfg.RAG.RerankTimeoutSeconds) * time.Second})
	history := memory.NewConversationHistoryManager(db)
	healthChecker := health.NewChecker("pilot-api",
		health.Dependency{Name: "redis", Check: redisClient.Ping},
		health.Dependency{Name: "mysql", Check: func(ctx context.Context) error { return memory.PingDB(ctx, db) }},
		health.Dependency{Name: "elasticsearch", Check: knowledgeStore.Ping},
	)
	sources := observability.NewSources(cfg.Observability, logStore)
	tools, err := agenttools.New(agenttools.Dependencies{Knowledge: knowledgeStore, Logs: logStore, Health: healthChecker})
	if err != nil {
		slog.Error("initialize agent tools", "error", err)
		os.Exit(1)
	}
	observationTools, err := agenttools.NewObservationTools(sources)
	if err != nil {
		slog.Error("initialize observation tools")
		os.Exit(1)
	}
	tools = append(tools, observationTools...)
	agentProvider, err := agentcore.New(startupCtx, chatModel.ToolCallingModel(), tools, cfg.Agent.MaxSteps, catalog.AgentSystem)
	if err != nil {
		slog.Error("initialize Eino ReAct agent", "error", err)
		os.Exit(1)
	}
	logPipeline := observability.NewLogPipeline(logStore, cfg.Observability.LogQueueSize)
	logPipeline.SetService(cfg.Observability.ServiceName)
	slog.SetDefault(logPipeline.Logger())
	chatController := controller.NewChatController(
		telemetry.WrapChatProvider(agentProvider, cfg.LLM.MainModel.Model), shortTerm, history,
		time.Duration(cfg.Agent.TimeoutSeconds)*time.Second,
	)
	knowledgeController := controller.NewKnowledgeController(knowledgeStore)
	observabilityController := controller.NewObservabilityController(logStore, sources)
	server := &http.Server{
		Addr: cfg.Server.Address,
		Handler: httpapi.NewRouter(healthChecker, httpapi.ChatRoutes{
			Chat: chatController.Chat, GetHistory: chatController.GetHistory, ClearHistory: chatController.ClearHistory,
		}, httpapi.KnowledgeRoutes{
			Upsert: knowledgeController.Upsert, Search: knowledgeController.Search, Delete: knowledgeController.Delete, SearchDetailed: knowledgeController.SearchDetailed,
		}, httpapi.ObservabilityRoutes{
			Middleware: telemetry.HTTPMiddleware(), MetricsPath: cfg.Observability.MetricsPath, Metrics: telemetry.MetricsHandler(),
			SearchLogs: observabilityController.SearchLogs,
			Alerts:     observabilityController.Alerts, QueryMetrics: observabilityController.Metrics,
			Logs: observabilityController.Logs, Traces: observabilityController.Traces, Overview: observabilityController.Overview,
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
	telemetryCtx, telemetryCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer telemetryCancel()
	if err := telemetry.Shutdown(telemetryCtx); err != nil {
		slog.Warn("flush telemetry failed", "error", err)
	}

	slog.Info("Pilot API stopped")
	logCtx, logCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer logCancel()
	if err := logPipeline.Close(logCtx); err != nil {
		fmt.Fprintf(os.Stderr, "pilot: flush runtime logs: %v\n", err)
	}
}
