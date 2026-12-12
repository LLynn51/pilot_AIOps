package observability

import (
	"context"
	"log/slog"
	"os"
	"strings"
)

type LogPipeline struct {
	logger *slog.Logger
	core   *logCore
}

func NewLogPipeline(store *LogStore, queueSize int) *LogPipeline {
	core := newLogCore(store, queueSize)
	console := slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})
	elastic := &elasticLogHandler{core: core, level: slog.LevelInfo}
	return &LogPipeline{logger: slog.New(fanoutHandler{handlers: []slog.Handler{console, elastic}}), core: core}
}

func (p *LogPipeline) Logger() *slog.Logger {
	return p.logger
}

// SetService is called before exposing the logger to concurrent requests.
func (p *LogPipeline) SetService(name string) {
	p.logger = p.logger.With("service", name)
}

func (p *LogPipeline) Close(ctx context.Context) error {
	return p.core.close(ctx)
}

type elasticLogHandler struct {
	core  *logCore
	level slog.Level
	attrs []slog.Attr
	group string
}

func (h *elasticLogHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level
}

func (h *elasticLogHandler) Handle(ctx context.Context, record slog.Record) error {
	attributes := make(map[string]any, len(h.attrs)+record.NumAttrs())
	for _, attr := range h.attrs {
		appendLogAttribute(attributes, h.group, attr)
	}
	record.Attrs(func(attr slog.Attr) bool {
		appendLogAttribute(attributes, h.group, attr)
		return true
	})
	h.core.enqueue(LogEntry{
		Timestamp: record.Time.UTC(), Level: record.Level.String(), Message: record.Message,
		TraceID: traceIDFromContext(ctx), Attributes: attributes,
	})
	return nil
}

func (h *elasticLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.attrs = append(append([]slog.Attr(nil), h.attrs...), attrs...)
	return &clone
}

func (h *elasticLogHandler) WithGroup(name string) slog.Handler {
	clone := *h
	if name = strings.TrimSpace(name); name != "" {
		if clone.group != "" {
			clone.group += "."
		}
		clone.group += name
	}
	return &clone
}

func appendLogAttribute(target map[string]any, group string, attr slog.Attr) {
	attr.Value = attr.Value.Resolve()
	if attr.Equal(slog.Attr{}) {
		return
	}
	key := attr.Key
	if group != "" {
		key = group + "." + key
	}
	if attr.Value.Kind() == slog.KindGroup {
		for _, child := range attr.Value.Group() {
			appendLogAttribute(target, key, child)
		}
		return
	}
	target[key] = attr.Value.Any()
}

type fanoutHandler struct {
	handlers []slog.Handler
}

func (h fanoutHandler) Enabled(ctx context.Context, level slog.Level) bool {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, level) {
			return true
		}
	}
	return false
}

func (h fanoutHandler) Handle(ctx context.Context, record slog.Record) error {
	for _, handler := range h.handlers {
		if handler.Enabled(ctx, record.Level) {
			if err := handler.Handle(ctx, record.Clone()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (h fanoutHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	handlers := make([]slog.Handler, 0, len(h.handlers))
	for _, handler := range h.handlers {
		handlers = append(handlers, handler.WithAttrs(attrs))
	}
	return fanoutHandler{handlers: handlers}
}

func (h fanoutHandler) WithGroup(name string) slog.Handler {
	handlers := make([]slog.Handler, 0, len(h.handlers))
	for _, handler := range h.handlers {
		handlers = append(handlers, handler.WithGroup(name))
	}
	return fanoutHandler{handlers: handlers}
}
