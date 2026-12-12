package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	componenttool "github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"

	"pilot/internal/observability"
)

type ObservationSource interface {
	Alerts(context.Context, observability.Query) ([]observability.Alert, error)
	Metrics(context.Context, observability.Query) ([]observability.MetricPoint, error)
	Traces(context.Context, observability.Query) ([]observability.TraceSpan, error)
	QueryLogs(context.Context, observability.Query) (observability.LogsResult, error)
}

func NewObservationTools(source ObservationSource) ([]componenttool.BaseTool, error) {
	if nilDependency(source) {
		return nil, fmt.Errorf("observability source required")
	}
	type handler func(context.Context, observability.Query) (any, error)
	specs := []struct {
		name, description string
		run               handler
	}{
		{"query_alerts", "查询 Prometheus 当前 firing/pending 告警；不提供已恢复告警历史。可按 service/status/severity 过滤。", func(ctx context.Context, q observability.Query) (any, error) { return source.Alerts(ctx, q) }},
		{"query_metrics", "查询真实 Prometheus 区间指标，query 是 PromQL，duration_minutes 范围 1-1440。", func(ctx context.Context, q observability.Query) (any, error) {
			points, err := source.Metrics(ctx, q)
			if err != nil {
				return nil, err
			}
			count := len(points)
			if count > q.Limit {
				points = points[count-q.Limit:]
			}
			return map[string]any{"items": points, "collected_count": count, "returned_count": len(points), "truncated": count > len(points), "summary": observability.MetricSummary(points)}, nil
		}},
		{"query_logs", "检索运行日志，可按 service/level/query/trace_id/时间窗过滤，返回预算内日志及省略统计。", func(ctx context.Context, q observability.Query) (any, error) { return source.QueryLogs(ctx, q) }},
		{"query_traces", "根据 trace_id 查询 Jaeger span。trace_id 必须是 16 或 32 位非零十六进制。duration_us 单位为微秒。", func(ctx context.Context, q observability.Query) (any, error) {
			if q.TraceID == "" {
				return nil, fmt.Errorf("trace_id required")
			}
			return source.Traces(ctx, q)
		}},
		{"analyze_anomaly", "基于真实指标的逐时间序列 MAD 启发式异常扫描；不是根因判定。query 为 PromQL。", func(ctx context.Context, q observability.Query) (any, error) {
			points, err := source.Metrics(ctx, q)
			if err != nil {
				return nil, err
			}
			return scanAnomalies(points, q.Limit), nil
		}},
	}
	result := make([]componenttool.BaseTool, 0, len(specs)+2)
	for _, spec := range specs {
		run := spec.run
		tool, err := toolutils.InferTool(spec.name, spec.description, func(ctx context.Context, q observability.Query) (any, error) {
			q, err := q.Normalize()
			if err != nil {
				return nil, err
			}
			value, err := run(ctx, q)
			if err != nil {
				return nil, err
			}
			encoded, err := json.Marshal(value)
			if err != nil {
				return nil, err
			}
			if len([]rune(string(encoded))) > q.OutputRunes {
				return nil, fmt.Errorf("tool output exceeds output_rune_budget; narrow query or lower limit")
			}
			return value, nil
		})
		if err != nil {
			return nil, err
		}
		result = append(result, tool)
	}
	clock, err := toolutils.InferTool("get_current_time", "获取当前 UTC 时间，供运维时间窗推断。", func(context.Context, struct{}) (map[string]string, error) {
		return map[string]string{"utc": time.Now().UTC().Format(time.RFC3339)}, nil
	})
	if err != nil {
		return nil, err
	}
	result = append(result, clock)
	topology, err := toolutils.InferTool("get_service_topology", "返回 Pilot 的配置依赖关系；不是动态服务发现，不代表依赖实际发生故障。", func(context.Context, struct{}) (any, error) {
		return map[string]any{"source": "configured_dependencies", "service": "pilot-api", "dependencies": []string{"redis", "mysql", "elasticsearch", "prometheus", "jaeger", "llm"}, "limitation": "配置关系，仅供排查参考；需查询运行证据验证"}, nil
	})
	if err != nil {
		return nil, err
	}
	return append(result, topology), nil
}

type anomalyResult struct {
	Method       string                      `json:"method"`
	Analyzed     int                         `json:"analyzed_samples"`
	Insufficient int                         `json:"insufficient_series"`
	Items        []observability.MetricPoint `json:"items"`
	Truncated    bool                        `json:"truncated"`
}

func scanAnomalies(points []observability.MetricPoint, limit int) anomalyResult {
	result := anomalyResult{Method: "per-series robust MAD > 3.5; descriptive only", Items: make([]observability.MetricPoint, 0)}
	groups := map[string][]observability.MetricPoint{}
	for _, p := range points {
		if p.Value == nil {
			continue
		}
		keys := make([]string, 0, len(p.Labels))
		for k := range p.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		identity := ""
		for _, k := range keys {
			identity += fmt.Sprintf("%q=%q;", k, p.Labels[k])
		}
		groups[identity] = append(groups[identity], p)
	}
	ids := make([]string, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		series := groups[id]
		if len(series) < 5 {
			result.Insufficient++
			continue
		}
		values := make([]float64, 0, len(series))
		for _, p := range series {
			values = append(values, *p.Value)
		}
		center := median(values)
		dev := make([]float64, len(values))
		for i, v := range values {
			dev[i] = abs(v - center)
		}
		mad := median(dev)
		result.Analyzed += len(series)
		for _, p := range series {
			delta := abs(*p.Value - center)
			if (mad > 0 && 0.6745*delta/mad > 3.5) || (mad == 0 && delta > 0) {
				if len(result.Items) < limit {
					result.Items = append(result.Items, p)
				} else {
					result.Truncated = true
				}
			}
		}
	}
	return result
}
func median(values []float64) float64 {
	v := append([]float64(nil), values...)
	sort.Float64s(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}
func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
