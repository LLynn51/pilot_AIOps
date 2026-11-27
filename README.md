# Pilot

Pilot 是一个按可运行纵向切片逐步构建的 AI 运维助手。本仓库直接采用进阶版架构，不保留旧版兼容实现。

## 当前进度

第一阶段 / 第 1 步：

- Gin HTTP 服务骨架
- `GET /api/v1/health/live` 存活探针
- 稳定的成功响应 envelope
- 进程信号监听与优雅关闭
- HTTP 路由测试

Chat、SSE、模型、前端、配置和外部依赖尚未接入。

## 运行

```powershell
go run ./cmd/pilot
```

服务默认监听 `http://localhost:8080`。验证存活接口：

```powershell
Invoke-RestMethod http://localhost:8080/api/v1/health/live
```

也可以改用其他端口：

```powershell
go run ./cmd/pilot -address :8081
```

## 测试

```powershell
go test ./...
```
