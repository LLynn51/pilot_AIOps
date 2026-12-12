# 整篇知识索引迁移与发布语义

新配置使用 `pilot_knowledge_chunks_v1`；旧 `pilot_knowledge` 保留。每个 Chunk 有独立向量、`doc_id/chunk_id`、原文 rune 区间及版本。切块按 UAX #29 字素边界进行，超大单字素明确拒绝。

## 迁移

在具备真实 ES、Embedding 凭据的环境执行：

```powershell
go run ./cmd/migrateknowledge -source pilot_knowledge
```

容器内使用 `/app/migrateknowledge -config /app/manifest/config/config.docker.yaml -source pilot_knowledge`。迁移逐文档发布，失败可重跑；相同内容和切块配置不重复生成向量。程序用 scroll 读取原文，不修改或删除旧索引。需要通过详细检索和文档数量检查后，由运维另行决定旧索引保留周期。

旧整篇索引或向量维度不兼容时，启动报错并指向本文；不会把旧正文当 Chunk 混入新查询。

## 上传、并发与失败

- 缺省逻辑 ID 由来源与标题生成；同标题/来源表示同一文档，需多个同名文档时显式提供 `id`。
- 完成全部 Embedding 与带独立物理版本的 bulk 写入后，通过 ES manifest 的 `if_seq_no/if_primary_term` 原子发布。
- 检索在融合前读取 manifest 快照，过滤未发布、旧版本和已删除文档。并发冲突返回 409；失败回滚仅删除本次 staging 版本，绝不删除整个 doc_id。
- 发布响应丢失时先读回确认；无法确认的 staging 保留，返回明确失败，可重试。后台清理失败记录告警，残余分块不可见；生产环境可另行增加孤儿版本清理任务。
- 删除先撤销 manifest，再清理指定旧版本。重复删除返回 `existed:false`。

## 检索

`GET /api/v1/knowledge/search/detailed?q=...` 返回通道分数、RRF、重排分数、方法与降级说明，即使零条命中也保留降级状态。普通检索仍返回数组，每条结果带相同状态。Agent 使用详细报告。BM25 与向量并行；任一通道失败显式降级，两路失败报错。

召回候选和每文档 Chunk 数量有预算。大量未清理旧版本可能占用候选窗口并降低召回率，但不会被作为有效知识返回。
