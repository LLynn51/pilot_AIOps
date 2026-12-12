# 基础修正与单 Agent 验收

日期：2026-12-12。范围对应 `SINGLE_AGENT_COMPLETION.md` 的两个阶段；参考 `pilot-v2` 的分层架构，同时针对数据丢失、误去重、观测口径和接口边界增加回归。

## 需求到证据

| 要求 | 实现与确定性证据 | 真实依赖证据 |
| --- | --- | --- |
| 知识库结果正常渲染与安全文本输出 | `web/app.js` 修复 document 遮蔽；行为测试覆盖渲染、删除失败、Chat 恢复 | 浏览器成功检索迁移后的 Smoke Test Runbook，显示 Chunk 区间与分数 |
| 前端测试与持续集成 | 6 个行为测试；CI 包含格式、vet、build、race、JS 语法、前端测试、tidy | [功能提交 Linux CI](https://github.com/LLynn51/pilot_AIOps/actions/runs/48962893203) 全部步骤成功 |
| 完整存储与遥测验收 | `cmd/e2echeck` 验证具体内容/身份，独立测试会话并清理 | Redis/MySQL 两条记录、精确文档、同一 Trace 日志、Prometheus 抓取、Jaeger Span 全部通过 |
| Prometheus/Jaeger/ES 查询 | `clients_test.go` 覆盖告警过滤、NaN/Inf、精确时间戳、父 Span、失败与响应预算 | Pilot 的告警、区间指标、日志、Trace API 均成功查询真实源；`promtool` 校验 2 条规则 |
| 只读工具与统一查询契约 | 类型化 schema、服务/级别/时间窗/数量校验、输出预算；typed nil 拒绝；逐序列 MAD | 真实 ReAct 调用知识工具；浏览器读取实际指标趋势、日志并查询到 4 个 Span |
| Unicode Chunk 与独立向量 | `chunker_test.go` 覆盖中文、组合字符、ZWJ、国旗、CRLF、区间覆盖、超大单字素拒绝 | 多块长文实际 Embedding/写入成功，检索到正文尾部独特标识 |
| 混合检索与可见降级 | Chunk RRF、精确 ID/短语增强、词法/模型重排、每文档限制；单路/双路失败测试 | 默认 hybrid + lexical 真实查询成功；空命中降级仍可在前端看到 |
| 安全替换与删除 | bulk 部分失败保留旧版本、并发 CAS 仅一个成功、发布响应丢失读回确认；未发布块过滤、重复删除测试 | 真实 ES 上传/检索/删除已通过；旧索引 1 份文档迁移成功且旧索引保留 |
| MySQL 冷恢复与上下文预算 | `context_test.go` 覆盖 Redis 空/失败/超时、双源失败、重复对话与长度预算 | 清空 Redis 后，真实模型从 MySQL 历史正确回复上一轮独特会话口令 |
| 摘要与跨进程存储安全 | 摘要字段与原始消息分开、旧数组兼容、失败退回提取式摘要；Redis WATCH 事务 | 4 个独立进程写入共 20 条无丢失/重复；真实 Redis 摘要在 256 rune 内且保留近期消息 |
| 调用指标与隐私边界 | 回归证明一次 ReAct = 2 次模型 + 1 次工具，usage 独立累计；span 无正文标识；日志关闭并发测试 | `/metrics` 与 Jaeger 查询可观察实际 `invoke_agent/chat/execute_tool/embeddings` 调用 |
| Prompt 管理 | 唯一内置 YAML、严格完整字段/未知字段/多文档校验，默认嵌入二进制 | Docker 服务使用同一内置目录；无额外 Prompt 文件部署依赖 |

## 已执行命令

- `./scripts/check.ps1`：通过，包含全包构建、vet、非缓存 Go 测试、6 个前端行为测试与模块/空白校验。
- `./scripts/verify-local.ps1`：通过；使用已有本地运行镜像 + 当前 Linux 二进制，真实 Docker/DashScope 全链路验证。
- `docker compose exec -T pilot /app/migrateknowledge -config /app/manifest/config/config.docker.yaml -source pilot_knowledge`：迁移 1 份文档，保留源索引。
- `docker compose exec -T prometheus promtool check config /etc/prometheus/prometheus.yml`：配置和两条告警规则通过。
- `./scripts/smoke.ps1`：独立身份写入、准确检索及清理通过。
- `./scripts/smoke.ps1 -IncludeChat`：宿主机完整链路通过，包含 MySQL 冷恢复和四个子进程 Redis 写入。
- `./scripts/verify-rerank.ps1`：临时容器、真实主模型排序通过；命中相关尾部 Chunk、分数完整、无降级，且实际 LLM 成功计数增长；测试文档和临时容器已清理。
- 浏览器：知识检索/分块显示、真实指标趋势、日志、Trace 查询通过；无 console error；实际默认视口 792px，内容宽度 777px，无横向溢出。

## 环境限制与后续范围

Windows 本机 `go test -race` 在当前 Go 1.26.1 / MinGW 环境遇到 DLL 加载失败（沙箱外同样失败）；Linux GitHub Actions 的 Go 1.24.10 race 已成功，不能把本机失败说成通过。

Docker Hub 在本次环境无法访问；正式 Dockerfile 的全新基础镜像拉取构建未成功。本次采用已安装 Alpine 运行镜像复用，实际运行和验证当前交叉编译二进制。

首次并行追加外部验收遇到 DashScope Embedding 响应读取超时，服务明确报错；随后串行宿主机完整 smoke 通过。可选模型重排初始固定 20 秒预算重复超时；修正为可配置的 `rag.rerank_timeout`，默认 60 秒、保留父请求截止时间，并增加分类/截止时间回归后，真实重排通过且未走词法降级。首次失败不计为成功记录。

最后增加 ES `timed_out` / 部分 shard 失败拒绝逻辑，避免不完整召回被标为完整成功；对应回归独立验证。最终分支的 CI 可从 [Actions](https://github.com/LLynn51/pilot_AIOps/actions?query=branch%3Acodex%2Fsingle-agent-completion) 查看。

残留失败/不确定发布的物理 Chunk 通过 manifest 过滤，不会当作有效知识；大量残留可能占用召回候选，生产化可再增加孤儿版本清理。摘要默认提取式，完整会话原文仍保存在 MySQL。

SSE、多 Agent、关联证据图、反馈情景记忆、HITL、MCP 与生产认证属于后续阶段，本次不宣称这些能力已经实现。
