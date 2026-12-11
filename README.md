# Pilot

Pilot 是一个按可运行纵向切片逐步构建的 AI 运维助手。本仓库直接采用进阶版架构，不保留旧版兼容实现。

## 当前进度

第一阶段 / 第 5 步：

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
- Eino v0.9.13 OpenAI-compatible ChatModel
- DashScope `qwen-plus` 模型配置
- `POST /api/v1/chat` 同步对话接口
- 浏览器同步对话表单与安全文本渲染
- Redis 短期会话上下文
- MySQL 长期会话历史与自动迁移
- `GET /api/v1/chat/history` 历史查询
- `DELETE /api/v1/chat/history` 会话清理
- Redis、MySQL readiness 检查
- 模型调用超时、请求大小限制和严格 JSON 校验
- 进程信号监听与优雅关闭
- 配置、健康检查、模型初始化、Chat 控制器、HTTP 路由和静态资源测试

同步 Chat、短期上下文和长期历史已经接入。SSE、工具调用、RAG 和可观测性数据源尚未接入。

## 运行

```powershell
Copy-Item .env.example .env
# 编辑 .env，填写 DASHSCOPE_API_KEY、MYSQL_ROOT_PASSWORD；按需填写 REDIS_PASSWORD
go run ./cmd/pilot
```

服务启动时会连接 Redis 和 MySQL，并自动迁移 `conversation_histories` 表；任一核心依赖不可用都会阻止启动。连接地址和连接池参数位于 `manifest/config/config.yaml`。

服务默认监听 `http://localhost:8080`。浏览器打开该地址即可进入 Pilot Console。验证存活接口：

```powershell
Invoke-RestMethod http://localhost:8080/api/v1/health/live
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

配置路径优先级为 `-config`、`PILOT_CONFIG`、`manifest/config/config.yaml`。例如：

```powershell
go run ./cmd/pilot -config C:\path\to\pilot.yaml
```

## 测试

```powershell
go test ./...
```
