<p align="center">
  <img src="web/public/static/favicon.svg" alt="Token Pulse" width="72" height="72" />
</p>

<h1 align="center">Token Pulse</h1>

LLM 推理性能测速工具：对 OpenAI 兼容网关发起矩阵式测速（多模型 × 多场景 × 多上下文档位 × 并发），采集 TTFT、Decode/Prefill 速度等指标，带异常检测与台账校准，结果入库并提供 Web 可视化。

- **后端**：Go + Gin + GORM（纯 Go SQLite，无 CGO）
- **前端**：Vue 3 + Element Plus + ECharts（Vite 构建，可嵌入二进制）

## 快速开始

```bash
# 完整构建：前端 + 嵌入前端的后端二进制 → bin/token-pulse
make embed

# 启动
./bin/token-pulse --port 8081 --data ./data
```

浏览器打开 `http://localhost:8081`。

### Docker 运行

镜像发布在 GitHub Container Registry，由 CI 自动构建：

| Tag | 说明 |
|---|---|
| `next` | 默认分支每次 push 的最新构建 |
| `latest` | 最新 release 版本 |
| `x.y.z` / `x.y` | 按 `v*` tag 发布的版本号 |

```bash
# 拉取镜像（next 为开发版，latest 为稳定版）
docker pull ghcr.io/youcd/tokenpulse:latest

# 启动：映射端口 + 挂载数据目录（SQLite 数据库持久化）
docker run -d --name token-pulse \
  -p 8081:8081 \
  -v $(pwd)/data:/app/data \
  -e TZ=Asia/Shanghai \
  --restart unless-stopped \
  ghcr.io/youcd/tokenpulse:latest
```

容器默认参数为 `--port 8081 --data ./data`，可通过追加参数覆盖：

```bash
docker run -d -p 9000:9000 ghcr.io/youcd/tokenpulse:latest --port 9000 --data /data
```

本地自行构建镜像：

```bash
docker build -t token-pulse .
```

开发调试可以直接跑源码，无需先构建：

```bash
make run                    # 等价于 go run . --port 8081 --data ./data
make run PORT=9000 DATA=/tmp/tp
```

> 注意是 `go run .` 而不是 `go run main.go`。后者只编译单个文件，
> 会找不到同包 `web_embed_stub.go` / `web_embed.go` 里的 `webEmbedded` 和 `embeddedDistFS`。

### 构建目标

| 命令 | 说明 |
|---|---|
| `make web` | 仅编译前端（Vite → `web/dist`） |
| `make server` | 仅编译后端，不嵌入前端（`web/dist` 可不存在） |
| `make embed` | 编译前端并嵌入后端二进制（默认目标） |
| `make clean` | 清理 `bin/` 与 `web/dist` |

前端嵌入通过 Go build tag 控制：`-tags embed_web` 启用（`web_embed.go`），
默认构建为纯后端（`web_embed_stub.go`）。也可使用 `./build.sh` 一键构建。

### 命令行参数

```
--port <端口>    服务端口（默认 8081）
--data <目录>    数据目录，存放 SQLite 数据库（默认 ./data）
```

## 功能特性

### 测速引擎（`internal/bench`）

- **单请求测速**：SSE 流式采集 TTFT、decode 窗口、usage token 数
- **矩阵编排**：模型 × 场景 × 上下文档位 × 并发 × 重复次数
- **SSE 实时事件**：`cfg / tick / point / status / finished` 推送
- **7 个场景**：creative（创意写作）、code（代码生成）、agent（Agent 调用）、
  translate（翻译）、asr（语音转写）、ocr（图像识别）、tts（语音合成）
- **8 种异常守卫**：早停、退化重复、软超限、空回复、TTFT 异常、
  输出异常、突发交付（网关缓冲冲刷）、停滞累积
- **密度台账**：prompt 密度锚点 + 分段线性插值预测（`ledger.go`）
- **校准**：probe 请求实测 token 密度，偏离超阈值自动重测（`calib.go`）
- **历史管理**：`results/` 目录 JSON 归档与加载（`history.go`）

### 服务端（`internal/server`）

- REST API + SSE 事件流（见下文）
- Provider 管理：sim（模拟器）/ openai（真实网关）两类，可拉取模型列表
- Run 分组管理
- 结果持久化：GORM + SQLite（WAL 模式，启动自动迁移建表）

### Web 界面（`web/`）

三个视图：**测速台**（配置 + 实时 Token Stream 监控）、
**测速结果**（指标卡片 / 图表 / 明细表）、**对比实验室**（多组对比 + 差异高亮）。
支持明暗主题切换、对比预设、CSV 导出。

## API 概览

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 健康检查 |
| GET | `/api/runs` | 运行记录列表 |
| POST | `/api/runs` | 启动测速（`MatrixConfig` JSON） |
| GET | `/api/runs/:run_id` | 运行详情 |
| DELETE | `/api/runs/:run_id` | 删除运行 |
| POST | `/api/runs/:run_id/stop` | 停止运行 |
| PUT | `/api/runs/:run_id/annotate` | 更新备注 |
| GET | `/api/events` · `/api/events/:run_id` | SSE 事件流 |
| GET/POST/PUT/DELETE | `/api/providers[/:id]` | Provider CRUD |
| POST | `/api/providers/:id/models` | 拉取模型列表 |
| GET/POST/PUT/DELETE | `/api/groups[/:id]` | 分组 CRUD |

启动测速的请求体（`MatrixConfig`）：

```json
{
  "models": ["qwen3-32b"],
  "scenarios": ["creative"],
  "contexts": [4096, 32768],
  "concurrencies": [1],
  "repeats": 3,
  "max_tokens": 1024,
  "temperature": 0.7,
  "cache": "bust",
  "reply_mode": "free",
  "gateway_url": "http://host:port/v1/chat/completions",
  "api_key": "sk-...",
  "timeout_s": 300
}
```

## 项目结构

```
token-pulse/
├── main.go                  # 入口：flag、日志、前端静态挂载
├── web_embed.go             # 前端嵌入（-tags embed_web）
├── web_embed_stub.go        # 纯后端桩（默认构建）
├── Makefile                 # web / server / embed / clean
├── build.sh                 # 一键构建脚本
├── Dockerfile               # 多阶段镜像构建（前端嵌入）
├── .github/workflows/       # CI：镜像构建推送 + tag 自动 release
├── internal/
│   ├── bench/               # 测速引擎
│   │   ├── one.go           #   单请求测速（SSE 采集）
│   │   ├── matrix.go        #   矩阵编排 + 事件流
│   │   ├── scenarios.go     #   7 个场景注册表
│   │   ├── anomaly.go       #   8 种异常守卫
│   │   ├── ledger.go        #   密度台账与插值
│   │   ├── calib.go         #   token 密度校准
│   │   └── history.go       #   results/ JSON 历史管理
│   ├── server/              # Gin HTTP 服务 + REST/SSE
│   ├── database/            # GORM + SQLite 持久化
│   └── models/              # 数据模型（Point 等）
├── web/                     # Vue 3 前端（Vite）
│   ├── src/components/tokenpulse/   # 视图组件
│   ├── src/theme.ts                 # 主题 + 图表取色
│   └── vite.config.ts               # dev 端口 3000，代理到后端
├── data/                    # SQLite 数据库（运行时生成）
├── results/                 # 测速结果 JSON 归档 + 台账
└── bin/                     # 构建产物（gitignore）
```

## 开发

```bash
# 后端（终端 1）
go run . --port 8081 --data ./data

# 前端热重载（终端 2）：http://localhost:3000，API 代理到 8081
cd web && npm install && npm run dev

# 测试（64 个用例）
go test ./...

# 静态检查
golangci-lint run
```

前端环境变量见 `web/.env.dev / .env.test / .env.pro`（`VITE_APP_API_URL`）。

## 数据存储

- `data/tokenpulse.db`：SQLite（WAL），runs / providers / groups 等表，启动自动迁移
- `results/`：每次运行的 JSON 归档、`*.anomaly.txt` 异常记录、
  `prefill-ledger.v1` / `delivery-ledger.v1` 台账文件

## 致谢

感谢 [zify9000/LLM-SPEED](https://github.com/zify9000/LLM-SPEED) ——
Token Pulse 的前身。密度台账、异常守卫、矩阵测速等核心思路都源于该项目，
本项目在其基础上用 Go + Vue 重写并扩展。