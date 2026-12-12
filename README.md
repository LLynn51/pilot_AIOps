# Pilot

Pilot 是基于 Go、Gin、Eino v0.9.13 的只读 AI 运维助手。当前完成基础修正和单 Agent 能力补齐：同步 ReAct、分层会话上下文、Chunk RAG，以及 Prometheus / Elasticsearch / Jaeger 真实数据查询。

## 能力

- 内嵌同域 Console：同步对话、知识写入/检索/删除、告警、指标趋势、预算日志和 Trace Span 查询。
- ReAct 工具：`search_knowledge`、`query_alerts`、`query_metrics`、`query_logs`、`query_traces`、`analyze_anomaly`、`get_service_topology`、`get_current_time`、`check_service_health`，保留旧 `search_runtime_logs` 工具。
- 告警来自 Prometheus 当前 firing/pending 数据，不承诺已恢复告警历史。异常扫描使用逐序列 MAD 启发式；配置拓扑不是动态服务发现或根因证据。
- 知识按 Unicode 字素边界切块，每块独立向量；BM25/向量并行召回、Chunk RRF、精确 ID/短语增强、词法或模型重排、每文档多样性限制。任一召回失败显式降级，两路失败报错。
- 可选模型重排使用 `rag.rerank_timeout`（默认 60 秒，范围 1–120），仍受整个 Agent 请求的父截止时间限制；超时、上游错误和非法排序输出有不同失败分类。
- 文档通过独立版本 staging + manifest CAS 发布。失败保留旧版本；并发替换返回 409；删除幂等。旧索引显式迁移，详见 [RAG_MIGRATION.md](docs/RAG_MIGRATION.md)。
- Redis 保存近期原始消息和独立的有界摘要，默认使用提取式压缩，支持注入其他 summarizer；Redis WATCH 事务防跨进程丢写。
- 并行、有时限地读取 Redis/MySQL，Redis 冷缓存可从 MySQL 恢复；保留合法的重复对话；部分上下文不可用时返回 `X-Context-Degraded: true`。
- `/metrics` 区分 Agent 执行与实际模型、工具、Embedding、RAG 调用；OTLP span 关联运行日志。指标与 span 不采集提示词、工具参数/正文或嵌入原文。
- Prompt 的唯一内置源为 `internal/prompts/prompts.yaml`；可用严格校验的 `prompts.path` 覆盖，默认随二进制内嵌。

SSE、多 Agent、跨信号证据图、反馈情景记忆、HITL 和 MCP 属于后续阶段。当前工作台面向本地可信环境，尚未接入认证/CORS/IP 限流。

## 启动

需要 Go 1.24.10+、Node.js 22+（前端测试）、Docker Compose 和 DashScope 凭据。默认主模型为 `qwen3.7-plus`，Embedding 为 `text-embedding-v3`。

```powershell
Copy-Item .env.example .env
# 填写 DASHSCOPE_API_KEY，并替换示例密码
docker compose up -d --build --wait
./scripts/smoke.ps1
docker compose exec -T pilot /app/e2echeck -config /app/manifest/config/config.docker.yaml
```

完整 E2E 会调用真实模型、写入独立测试会话/文档，并清理这些测试资源；仅在本地或隔离环境运行。它验证长文尾部 Chunk、回答、Redis/MySQL 内容、清空 Redis 后的口令恢复、四个独立进程并发写入、摘要预算、日志、Prometheus 抓取与 Jaeger Trace，以及 Pilot 的数据源查询接口。

如果 Docker Hub 不通且本机已有 `pilot-pilot:latest`，可用 `./scripts/verify-local.ps1` 交叉编译 Linux 二进制并复用已有运行镜像完成相同 E2E。该脚本需要可运行的 Go 环境，不会替代全新环境下的正式 Dockerfile 构建。

| 服务 | 地址 |
| --- | --- |
| Pilot Console | http://localhost:8080 |
| Grafana | http://localhost:3000（账号密码来自 `.env`） |
| Prometheus | http://localhost:9090 |
| Jaeger | http://localhost:16686 |
| Elasticsearch | http://localhost:9200 |
| MySQL 宿主机端口 | 3307（容器内仍为 3306） |

只在宿主机运行服务：先启动依赖，再执行 `go run ./cmd/pilot`。配置路径优先级为 `-config`、`PILOT_CONFIG`、`manifest/config/config.yaml`；启动前加载根目录 `.env`，不覆盖已有环境变量。核心存储依赖不可用时阻止启动，健康检查只公开依赖名与状态。

## API

除 `/metrics` 外使用统一 JSON envelope：`success/code/message/data`。内部错误不直接返回客户端。参数错误 400，并发版本冲突 409，上游模型错误 502，依赖错误 503。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/api/v1/health/live`、`/health/ready`、`/health` | 存活、就绪、综合健康（后两项同 `/api/v1` 前缀） |
| POST | `/api/v1/chat` | `user_id/session_id/query` 同步对话 |
| GET / DELETE | `/api/v1/chat/history` | 按用户和会话查询/清理历史 |
| POST | `/api/v1/knowledge/documents` | JSON `id/title/content/source/metadata` 写入，返回 `chunk_count` |
| GET | `/api/v1/knowledge/search?q=...&limit=10` | Chunk 数组，包含来源与阶段分数 |
| GET | `/api/v1/knowledge/search/detailed?q=...` | 含零命中降级状态的完整报告 |
| DELETE | `/api/v1/knowledge/documents/:id` | 删除逻辑文档所有有效块，返回 `existed` |
| POST | `/api/v1/observability/alerts` | 当前活跃告警 |
| POST | `/api/v1/observability/metrics` | 区间指标与摘要 |
| POST | `/api/v1/observability/logs` | 预算内日志及采集/返回/省略统计 |
| POST | `/api/v1/observability/traces` | 按 `trace_id` 查询，耗时单位 `duration_us` |
| POST | `/api/v1/observability/overview` | 并发查询告警/指标/日志，显式返回部分失败 |
| GET | `/api/v1/observability/logs` | 兼容数组输出，支持 `q/level/service/trace_id/duration_minutes/limit` |

可观测性 POST 示例：

```powershell
$body = @{ service = "pilot-api"; duration_minutes = 30; level = "error"; limit = 50; output_rune_budget = 12000 } | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri http://localhost:8080/api/v1/observability/logs -ContentType application/json -Body $body
```

`duration_minutes` 默认 30，上限 1440；日志/告警/Trace `limit` 默认 50，上限 500。日志支持 all/debug/info/warn/warning/error/fatal；HTTP/Agent 共用校验。PromQL 用 `query` 字段，默认 `up`；指标源返回 NaN/Inf 时用 `value:null` 和 `special` 保留原语义。日志和工具输出有明确预算，超预算不会静默冒充完整结果。

## 验证

```powershell
./scripts/check.ps1            # 格式、vet、build、Go/前端测试、tidy、空白检查
./scripts/check.ps1 -Race      # 需要可工作的本机 CGO/C 编译器
./scripts/smoke.ps1 -IncludeChat # 宿主机方式运行真实 E2E
./scripts/verify-rerank.ps1      # 临时容器验证真实模型重排，要求本机已有最新 Pilot 镜像
```

GitHub Actions 在每次 push/PR 上运行 Linux 的同一组门禁，包含 `go test -race -count=1 ./...`。验收范围与环境限制见 [SINGLE_AGENT_ACCEPTANCE.md](docs/SINGLE_AGENT_ACCEPTANCE.md)。

项目入口是 `cmd/pilot`；`internal/ai` 提供模型/工具/Agent，`internal/knowledge` 提供版本化 Chunk RAG，`internal/memory` 提供分层上下文，`internal/observability` 提供查询与遥测，`internal/prompts` 提供严格 Prompt 目录。浏览器资产在 `web` 中内嵌。
