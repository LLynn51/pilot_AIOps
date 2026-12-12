package tools

import (
	"context"
	"fmt"
	"strings"

	componenttool "github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"

	"pilot/internal/health"
	"pilot/internal/knowledge"
	"pilot/internal/observability"
)

type KnowledgeSearcher interface {
	Search(ctx context.Context, query string, limit int) ([]knowledge.SearchResult, error)
}

type LogSearcher interface {
	Search(ctx context.Context, query, level string, limit int) ([]observability.LogEntry, error)
}

type HealthReporter interface {
	Report(ctx context.Context) health.Report
}

type Dependencies struct {
	Knowledge KnowledgeSearcher
	Logs      LogSearcher
	Health    HealthReporter
}

type knowledgeInput struct {
	Query string `json:"query" jsonschema:"required,description=要检索的故障现象、服务名或排障主题"`
	Limit int    `json:"limit,omitempty" jsonschema:"description=返回条数，范围 1 到 5"`
}

type knowledgeFact struct {
	DocID   string  `json:"doc_id"`
	ChunkID string  `json:"chunk_id"`
	Title   string  `json:"title"`
	Source  string  `json:"source,omitempty"`
	Content string  `json:"content"`
	Score   float64 `json:"score"`
}

type knowledgeOutput struct {
	Items       []knowledgeFact `json:"items"`
	Degraded    bool            `json:"degraded"`
	Limitations []string        `json:"limitations,omitempty"`
}

type logInput struct {
	Query string `json:"query,omitempty" jsonschema:"description=日志消息或属性关键字，可留空"`
	Level string `json:"level,omitempty" jsonschema:"description=可选日志级别 INFO、WARN 或 ERROR"`
	Limit int    `json:"limit,omitempty" jsonschema:"description=返回条数，范围 1 到 20"`
}

type healthInput struct{}

func New(deps Dependencies) ([]componenttool.BaseTool, error) {
	if deps.Knowledge == nil || deps.Logs == nil || deps.Health == nil {
		return nil, fmt.Errorf("agent tool dependencies are incomplete")
	}
	knowledgeTool, err := toolutils.InferTool("search_knowledge",
		"检索内部运维手册、故障案例和最佳实践。需要历史经验或标准步骤时调用。",
		func(ctx context.Context, input knowledgeInput) (knowledgeOutput, error) {
			input.Query = strings.TrimSpace(input.Query)
			if input.Query == "" {
				return knowledgeOutput{}, fmt.Errorf("query is required")
			}
			limit := clamp(input.Limit, 3, 1, 5)
			var results []knowledge.SearchResult
			var err error
			output := knowledgeOutput{}
			if detailed, ok := deps.Knowledge.(interface {
				SearchDetailed(context.Context, string, int) (knowledge.SearchReport, error)
			}); ok {
				report, e := detailed.SearchDetailed(ctx, input.Query, limit)
				results = report.Items
				err = e
				output.Degraded = report.Degraded
				output.Limitations = report.Limitations
			} else {
				results, err = deps.Knowledge.Search(ctx, input.Query, limit)
			}
			if err != nil {
				return knowledgeOutput{}, err
			}
			facts := make([]knowledgeFact, 0, len(results))
			for _, result := range results {
				facts = append(facts, knowledgeFact{
					DocID: result.Document.DocID, ChunkID: result.Document.ChunkID,
					Title: result.Document.Title, Source: result.Document.Source,
					Content: truncate(result.Document.Content, 4000), Score: result.Score,
				})
			}
			output.Items = facts
			return output, nil
		})
	if err != nil {
		return nil, fmt.Errorf("create knowledge tool: %w", err)
	}
	logTool, err := toolutils.InferTool("search_runtime_logs",
		"检索 Pilot 结构化运行日志。需要确认近期错误、请求上下文或 Trace ID 时调用。",
		func(ctx context.Context, input logInput) ([]observability.LogEntry, error) {
			level := strings.ToUpper(strings.TrimSpace(input.Level))
			if level != "" && level != "INFO" && level != "WARN" && level != "ERROR" {
				return nil, fmt.Errorf("unsupported log level %q", level)
			}
			return deps.Logs.Search(ctx, strings.TrimSpace(input.Query), level, clamp(input.Limit, 10, 1, 20))
		})
	if err != nil {
		return nil, fmt.Errorf("create runtime log tool: %w", err)
	}
	healthTool, err := toolutils.InferTool("check_service_health",
		"检查 Pilot 及 Redis、MySQL、Elasticsearch 等核心依赖的当前就绪状态。",
		func(ctx context.Context, _ healthInput) (health.Report, error) {
			return deps.Health.Report(ctx), nil
		})
	if err != nil {
		return nil, fmt.Errorf("create health tool: %w", err)
	}
	return []componenttool.BaseTool{knowledgeTool, logTool, healthTool}, nil
}

func clamp(value, fallback, minimum, maximum int) int {
	if value == 0 {
		return fallback
	}
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
