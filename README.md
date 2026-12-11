# Pilot

Pilot 是一个按可运行纵向切片逐步构建的 AI 运维助手。本仓库直接采用进阶版架构，不保留旧版兼容实现。

## 当前进度

第一阶段 / 第 11 步：

- Gin HTTP 服务骨架
- `GET /api/v1/health/live` 存活探针
- `GET /api/v1/health/ready` 就绪探针
- `GET /api/v1/health` 综合健康状态
- 稳定的成功响应 envelope
- 稳定且不泄漏内部错误的失败 envelope
- 严格 YAML 配置和配置路径优先级
- Go 二进制内嵌并同域托管 SPA
- 智能对话、可观测性、知识库三个可切换工作区
- 前端读取真实健康接口显示服务状态
- Eino v0.9.13 OpenAI-compatible ChatModel 与 ReAct Agent
- DashScope `qwen-plus` 模型配置
- `POST /api/v1/chat` 同步对话接口
- 浏览器同步对话表单与安全文本渲染
- Redis 短期会话上下文
- MySQL 长期会话历史与自动迁移
- `GET /api/v1/chat/history` 历史查询
- `DELETE /api/v1/chat/history` 会话清理
- Elasticsearch 知识索引自动创建
- `POST /api/v1/knowledge/documents` 文档写入
- `GET /api/v1/knowledge/search` BM25 + dense_vector 混合检索
- `DELETE /api/v1/knowledge/documents/:id` 文档删除
- Eino Agent 自主调用知识检索、运行日志和健康检查工具
- Redis、MySQL、Elasticsearch readiness 检查
- Prometheus `/metrics` 暴露 Go、进程、HTTP 与模型调用指标
- OpenTelemetry OTLP Trace 导出与 W3C Trace Context 传播
- HTTP 响应 `X-Trace-ID`、Agent 调用 span 与工具调用子 span
- 可观测性工作区读取当前进程真实指标
- Docker 多阶段应用镜像
- Redis、MySQL、Elasticsearch、Jaeger、Prometheus、Grafana 一键编排
- Prometheus 抓取配置、Grafana 数据源与 Pilot Overview 仪表板预配置
- PowerShell 端到端烟雾验收脚本
- 结构化运行日志异步写入 Elasticsearch
- 日志自动关联 OpenTelemetry Trace ID
- `GET /api/v1/observability/logs` 日志检索接口
- 工作台日志检索与 Grafana Elasticsearch Logs 数据源
- `search_knowledge`、`search_runtime_logs`、`check_service_health` 三个类型安全工具
- 工具调用轮次上限、结果长度限制与提示注入防护
- DashScope `text-embedding-v3` 的 Eino Embedding 组件
- Elasticsearch cosine KNN 向量召回与 RRF 排名融合
- 旧索引 dense_vector 映射自动补齐
- 模型调用超时、请求大小限制和严格 JSON 校验
- 进程信号监听与优雅关闭
- 配置、健康检查、模型初始化、Chat 控制器、HTTP 路由和静态资源测试

同步 ReAct Agent、会话记忆、BM25 + 向量混合 RAG、Prometheus 指标、OTLP Trace、Elasticsearch 运行日志与完整本地依赖编排已经接入。按当前阶段约定，SSE 暂不实现。

## 运行

推荐直接启动完整环境：

```powershell
Copy-Item .env.example .env
# 编辑 .env，至少填写 DASHSCOPE_API_KEY，并替换示例密码
docker compose up -d --build
docker compose ps
./scripts/smoke.ps1
```

完整环境入口：

- Pilot Console：`http://localhost:8080`
- Grafana：`http://localhost:3000`（账号来自 `.env`）
- Jaeger：`http://localhost:16686`
- Prometheus：`http://localhost:9090`
- Elasticsearch：`http://localhost:9200`

`smoke.ps1` 默认验证 readiness、知识写入/检索与 Prometheus 指标；需要同时调用真实模型时使用 `./scripts/smoke.ps1 -IncludeChat`。

只在宿主机运行 Go 服务时，先自行启动中间件，再执行：

```powershell
go run ./cmd/pilot
```

服务启动时会连接 Redis、MySQL 和 Elasticsearch，自动迁移 `conversation_histories` 表并创建 `pilot_knowledge` 索引；任一核心依赖不可用都会阻止启动。宿主机连接参数位于 `manifest/config/config.yaml`，容器连接参数位于 `manifest/config/config.docker.yaml`。

服务默认监听 `http://localhost:8080`。浏览器打开该地址即可进入 Pilot Console。验证存活接口：

```powershell
Invoke-RestMethod http://localhost:8080/api/v1/health/live
Invoke-WebRequest http://localhost:8080/metrics
```

同步 Chat API：

```powershell
$body = @{
  user_id = "user-1"
  session_id = "session-1"
  query = "线上 API 延迟升高时应该如何排查？"
} | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri http://localhost:8080/api/v1/chat -ContentType "application/json" -Body $body
```

写入并检索知识：

```powershell
$document = @{
  title = "API 延迟排查手册"
  source = "runbook"
  content = "先检查错误率、P95 延迟和下游依赖耗时。"
} | ConvertTo-Json
Invoke-RestMethod -Method Post -Uri http://localhost:8080/api/v1/knowledge/documents -ContentType "application/json" -Body $document
Invoke-RestMethod "http://localhost:8080/api/v1/knowledge/search?q=延迟&limit=10"
```

查询运行日志：

```powershell
Invoke-RestMethod "http://localhost:8080/api/v1/observability/logs?level=ERROR&limit=50"
```

配置路径优先级为 `-config`、`PILOT_CONFIG`、`manifest/config/config.yaml`。例如：

```powershell
go run ./cmd/pilot -config C:\path\to\pilot.yaml
```

## 测试

```powershell
go test ./...
```
