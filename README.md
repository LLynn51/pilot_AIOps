# Pilot

Pilot 是一个按可运行纵向切片逐步构建的 AI 运维助手。本仓库直接采用进阶版架构，不保留旧版兼容实现。

## 当前进度

第一阶段 / 第 3 步：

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
- 进程信号监听与优雅关闭
- 配置、健康检查、HTTP 路由和静态资源测试

Chat、SSE、模型和外部依赖尚未接入。当前前端只展示真实已实现能力，不生成模拟业务数据。

## 运行

```powershell
go run ./cmd/pilot
```

服务默认监听 `http://localhost:8080`。浏览器打开该地址即可进入 Pilot Console。验证存活接口：

```powershell
Invoke-RestMethod http://localhost:8080/api/v1/health/live
```

配置路径优先级为 `-config`、`PILOT_CONFIG`、`manifest/config/config.yaml`。例如：

```powershell
go run ./cmd/pilot -config C:\path\to\pilot.yaml
```

## 测试

```powershell
go test ./...
```
