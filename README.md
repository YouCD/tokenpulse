<p align="center">
  <img src="web/public/static/favicon.svg" alt="Token Pulse" width="72" height="72" />
</p>

<h1 align="center">Token Pulse</h1>

LLM 推理性能测速工具：对 OpenAI 兼容网关发起矩阵式测速（多模型 × 多场景 × 多上下文档位 × 并发），采集 TTFT、Decode/Prefill 速度等指标，带异常检测与台账校准，结果入库并提供 Web 可视化。

- **后端**：Go + Gin + GORM（纯 Go SQLite，无 CGO）
- **前端**：Vue 3 + Element Plus + ECharts（Vite 构建，可嵌入二进制）

## 设计宗旨

**测真话。** 对 OpenAI 兼容网关做矩阵式推理性能测速，而每一个读数都必须诚实于自己的测量条件。速度数字本身不难采；难的是能回答“这个数字是在什么条件下测出来的”——档位的语料、温度、思考参数、缓存、网络往返，任何一项悄悄变了而读数没变，数字就是撒谎。

四条操作原则：

1. **标签不能说谎。** 上下文档位写多少就测多少，场景写什么就发什么语料；语料 `go:embed` 进二进制、温度锁 0、思考参数与部署上限靠探针实测。条件说谎时必须响：异常守卫、上下文偏档/偏短检测、部署上限自动检测都为此存在。
2. **条件固定，异常留痕，不洗数据。** 异常只提示、不改读数、不替换点位；不重试到数字好看为止；口径变更（净/毛口径、缓存扣除）明说旧数据作废、重跑基线。
3. **run 内只标记，重测由用户发起。** 上下文问题（偏档 >±15% 的 `ctx_deviation`、硬溢出 400 的 `ctx_overflow`）在 run 内**不自动补救**：只标记、不改读数。整个测试结束后，密度台账已含本轮全部观测——溢出拒收时服务端自报的 token 数也是一次测量，同样入台账——此时用户经 ↻ / 重测入口决定是否重测：重测 run 按完整上下文定尺寸，自然收敛，结果**就地并回原 run 的对应档位行**——旧读数存档进 `point_revisions`（审计不销毁），并入次数计入「轮次」列（该档测试次数：要求测 N 次即 0…N-1，重测并入 +1），run 级聚合重算；重测 run 本身不进列表、仅作审计源留库。run 内自动重测被明确放弃：它会在台账半知时花掉一次测量，还把问题藏在校正后面。
4. **实测优先于猜测。** 能用探针实测的不靠先验（密度探针、思考参数探测、上限探测）；先验只是探针失败时的兜底，且兜底留痕（prior / probe / run 来源标注）。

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

### 命令行测速 `bench`

不启 Web 服务直接测，默认双场景 + 4k–128k 六档，并发写死 1、温度写死 0，落库到同一 `--data` 目录（Web 可见、共享密度台账）：

```bash
cp bench.example.yaml bench.local.yaml   # 样例配置，填好网关地址、密钥与模型
token-pulse bench --config ./bench.local.yaml
token-pulse bench --url http://127.0.0.1:8000/v1 --model <模型> --ctx 4096 --dry-run   # 只预览计划点数
token-pulse bench --config ./bench.local.yaml --format json --output ./result.json
```

`--config` 为 YAML（`api_key` 放文件里，flag > 文件 > 环境变量 `TOKENPULSE_API_KEY`）；`--scenario` / `--ctx` / `--model` 可重复或逗号分隔，默认 `creative,code` 与六档上下文档位。

## 功能特性

### 测速引擎（`internal/bench`）

- **单请求测速**：SSE 流式采集 TTFT、decode 窗口、usage token 数；瞬态传输错误有限重试
- **矩阵编排**：模型 × 场景 × 上下文档位 × 并发 × 重复次数
- **SSE 实时事件**：`cfg / tick / point / status / preview / stopped / finished` 推送
- **2 个场景**：creative（写作）、code（开发）；场景措辞与 LLM-SPEED 逐字对齐，
  语料 `go:embed` 内嵌（`corpusdata/`），单二进制零配置即可复现同一 prompt 材料
- **12 种异常守卫**（run 内仍发 11 种；`ctx_retry` 保留作历史数据展示）：早停、退化重复、软超限、空回复、TTFT 异常、输出异常、
  突发交付（网关缓冲冲刷）、停滞累积、上下文偏档（实测 prompt 偏离档位标签 ±15%）、
  上下文偏短（服务端实测短于档位 >5% 且 ≥2048 token，LLM-SPEED `_ctx_short` 口径）、
  上下文溢出（硬 400 标记：服务端自报 token 数写入密度台账，不自动重测）、
  上下文校正重测（历史留痕：旧版 run 内自动校正的 provenance，现已不发）
- **密度台账**：字符/token 系数按实测 WMA 学习（探针先行、逐点冻结），
  填充量按场景先验或实测密度构造（`matrix.go` / `density.go`）；
  嵌套前缀记账（LLM-SPEED ADR-0005）：最近实测锚点 + 增量段边际密度
  WMA，锚点之上的档位按「已知前缀 + 增量 × 边际」构造，偏差不再随档位放大；
  跨运行持久化（SQLite `density_ledgers`，按分词器口径分子表、分段线性插值、
  收口重放不覆写）：热 run 的档位直接落在 ±1% 内，冷 run 的首档漂移
  由上一轮锚点收敛
- **部署上限感知**：400 文本自动识别 `maximum context length`，超上限档位跳过、
  贴边档位裁剪重测（`ctxplan.go`）
- **缓存命中记账**：网关上报的缓存命中计入净 prefill 口径（`cache_hit` /
  `prefill_uncached`）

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
| GET | `/api/events/:run_id` | SSE 事件流（多订阅者广播扇出，各自收到完整事件） |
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
  "temperature": 0,
  "cache": "bust",
  "reply_mode": "echo",
  "thinking": "auto",
  "base_url": "http://host:port/v1/chat/completions",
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
│   │   ├── matrix_scenarios.go # 场景定义（措辞 / 先验 / 长度指引）
│   │   ├── corpus.go        #   内嵌语料加载与流构造（corpusdata/）
│   │   ├── anomaly.go       #   12 种异常守卫
│   │   ├── density.go       #   跨运行密度台账（append-only 观测行 + 子表插值）
│   │   ├── recheck.go       #   用户发起校正重测：档位构建史割线/锚校正
│   │   └── ctxplan.go       #   部署上限感知与贴边裁剪
│   ├── server/              # Gin HTTP 服务 + REST/SSE
│   ├── database/            # GORM + SQLite 持久化
│   └── models/              # 数据模型（Point 等）
├── web/                     # Vue 3 前端（Vite）
│   ├── src/components/tokenpulse/   # 视图组件
│   ├── src/theme.ts                 # 主题 + 图表取色
│   └── vite.config.ts               # dev 端口 3000，代理到后端
├── data/                    # SQLite 数据库（运行时生成）
└── bin/                     # 构建产物（gitignore）
```

## 开发

```bash
# 后端（终端 1）
go run . --port 8081 --data ./data

# 前端热重载（终端 2）：http://localhost:3000，API 代理到 8081
cd web && npm install && npm run dev

# 测试
go test ./...

# 静态检查
golangci-lint run
```

前端环境变量见 `web/.env.dev / .env.test / .env.pro`（`VITE_APP_API_URL`）。

## 数据存储

- `data/tokenpulse.db`：SQLite（WAL），runs / points / providers / groups 等表，
  启动自动迁移；异常以 JSON 列随点位存档
- 密度台账为 run 内内存账本（不持久化）：每次 run 从先验重新学习，
  跨 run 不可比时以重跑基线为准

## 致谢

感谢 [zify9000/LLM-SPEED](https://github.com/zify9000/LLM-SPEED) ——
Token Pulse 的前身。密度台账、异常守卫、矩阵测速等核心思路都源于该项目，
本项目在其基础上用 Go + Vue 重写并扩展。