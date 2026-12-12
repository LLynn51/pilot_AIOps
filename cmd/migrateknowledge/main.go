package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"pilot/internal/ai/embeddings"
	"pilot/internal/config"
	"pilot/internal/knowledge"
	"pilot/pkg/envloader"
	"time"
)

func main() {
	path := flag.String("config", "", "target configuration")
	source := flag.String("source", "", "explicit legacy source index (kept unchanged)")
	flag.Parse()
	if err := run(*path, *source); err != nil {
		fmt.Fprintln(os.Stderr, "knowledge migration failed:", err)
		os.Exit(1)
	}
}
func run(path, source string) error {
	if err := envloader.Load(); err != nil {
		return fmt.Errorf("environment load failed")
	}
	cfg, err := config.Load(config.ResolvePath(path))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	embedder, err := embeddings.NewDashScope(cfg.LLM.EmbeddingModel)
	if err != nil {
		return err
	}
	store, err := knowledge.NewStore(ctx, cfg.Elasticsearch, embedder, cfg.LLM.EmbeddingModel.Dimensions, cfg.RAG)
	if err != nil {
		return err
	}
	count, err := store.MigrateWholeIndex(ctx, source)
	if err != nil {
		return fmt.Errorf("after %d documents: %w", count, err)
	}
	fmt.Printf("Migrated %d documents; legacy index preserved.\n", count)
	return nil
}
