<div align="center">

# RecallVault

**隐私优先、零手动整理的个人碎片记忆库与防腐离线知识归档系统。**

专为 **2C4G 单机自托管** 工程化打磨：`docker compose up -d` 启动仅 **6.5 秒**、全栈镜像压缩拉取仅 **486.5 MiB**、默认待机内存 **153.8 MiB**，支持纯离线运行，零外部商业大模型 API 依赖。

[English](./README.md) | **简体中文**

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go 1.24+ Pure Static](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8.svg)](./services/go-core)
[![Python 3.12 ONNX CPU](https://img.shields.io/badge/Python-3.12%20ONNX%20CPU-3776AB.svg)](./services/py-intel)
[![Next.js 15 App Router](https://img.shields.io/badge/Next.js-15%20App%20Router-000000.svg)](./apps/web)

</div>

---

## 核心特性

- **零摩擦多通道采集**：支持全局 `Ctrl+V` 剪贴板截图/网址录入、文件夹批量拖拽（浏览器 Web Worker 离线 SHA-256 预检秒传）、Netscape `bookmarks.html` 书签导入、三平台纯静态 **`recall-agent`** 截图目录守护进程（`6.3–6.9 MB`，零 libc 依赖），以及最小权限 **Manifest V3 浏览器扩展**（`Alt+S` 捕获登录墙后已渲染 DOM 快照）。
- **中英双语多模态 `Cmd+K` 混合检索**：三路并行召回——PostgreSQL GIN 全文检索（纯 Go CJK 二元切词 + 代码标识符拆分）、`multilingual-e5-small` 384 维文本语义向量、`SigLIP 2` 768 维跨模态视觉向量，严格使用 RRF（`k = 60`）倒数排名融合，并内置 `380 ms` 冷模型 FTS 优雅降级与后台单飞预热。
- **零手动整理自动主题聚类**：基于归一化 384 维向量的无监督 `HDBSCAN` 聚类，自动归纳双语主题标签并通过 SSE 实时推送至工作台。
- **防链接腐烂离线归档与 404 巡检**：服务端清洗保存网页 DOM 快照，Next.js RSC + Shiki 服务端代码高亮（客户端 JS **0 字节**泄漏）；低优先级反腐巡检内置 SSRF 防护与 `403`/`429` WAF 防误报状态机；支持免登录公开合集页与纯离线中英 `next/og` 分享卡片。
- **单机到集群零代码改动**：单一 `CGO_ENABLED=0` Go 二进制支持 `--mode=all`（6 容器闲时 `153.8 MiB`）与 `--mode=gateway` + 多 `--mode=worker` 集群拆分，以及默认 Noop 零开销、按需开启的 OpenTelemetry + Jaeger 全链路追踪。

---

## 系统架构与流量分流

```mermaid
flowchart LR
    Browser["浏览器工作台 / Cmd+K / Ctrl+V"] --> Caddy["Caddy 2 边缘入口 (:8080)"]
    Agent["recall-agent (6.3-6.9 MB 纯静态)"] -->|Bearer rv_pat_| Caddy
    Ext["MV3 浏览器扩展 (Alt+S 登录态 DOM)"] -->|Bearer rv_pat_| Caddy

    Caddy -->|"/* (控制面与 RSC 渲染)"| Web["Next.js 15 App Router (apps/web)"]
    Caddy -->|"/direct/* (直传 / 缩略图 / SSE)"| Go["Go 核心数据面 (CGO_ENABLED=0)"]

    Web -->|"X-Internal-Secret JSON + 30s 短票"| Go
    Go -->|"PG16 pgvector 0.8.7 (FTS + HNSW)"| PG[("PostgreSQL 16")]
    Go -->|"Streams 双优先级队列 / Lua 限流 / Pub/Sub"| Valkey[("Valkey 8")]
    Go -->|"内容寻址原件与 480px JPEG 缩略图"| Disk[("本地卷存储")]
    Go -->|"内网 gRPC (32 MiB 上限, W3C traceparent)"| Py["Python 3.12 ONNX 计算池 (services/py-intel)"]
    Py -->|"spawn 隔离进程 (os._exit 秒级回收)"| Models["RapidOCR + E5-Small + SigLIP 2 + HDBSCAN"]
```

- **严格控制面 / 数据面物理隔离**：Next.js 永不代理大文件上传、缩略图二进制流与长连接 SSE；仅签发 `HttpOnly` 会话 Cookie 与 30 秒 HMAC 短票，所有 `/direct/*` 流量由 Caddy 直通 Go（缩略图与原件使用 15 分钟 `blob:read` 独立短票）。
- **纯内网无状态计算池**：`py-intel` 永不对外暴露端口、不消费 Valkey Streams、不直连 PostgreSQL；Go Worker 是队列唯一消费者与业务库唯一写入者。

---

## 实测资源与性能数据总表

以下全部指标均来自本仓库真实容器压测与实机剖析，无任何手写估算。完整原始记录与一键复现命令见 [benchmarks/README.md](./benchmarks/README.md)。

### 部署资源基线（`deploy/docker-compose.yml`）

| 指标 | 实测值 | 2C4G 目标 |
| :--- | :--- | :--- |
| 冷启动就绪耗时（`docker compose up -d`） | **`6.5 秒`**（9 容器集群模式 `6.7 秒`） | `< 30 秒` |
| 6 镜像总压缩拉取体积 | **`486.5 MiB`**（`go-core` 10.2 / `valkey` 16.6 / `caddy` 23.6 / `web` 84.6 / `pgvector` 153.1 / `py-intel` 198.4） | `< 1 GiB` |
| 6 容器默认待机内存（OTel Noop、卸载后） | **`153.8 MiB`**（`go-core` 8.4 / `py-intel` 36.9 / `web` 54.9 / `pg` 30.7 / `edge` 17.4 / `valkey` 5.6） | `< 600 MiB` |
| 6 容器全热态活跃内存（80+ 资产、三模型全驻留） | **`1,067.4 MiB`**（`~1.04 GiB`） | `< 2.5 GiB` |
| 浏览器 JS 泄漏体积（`shiki` + `@opentelemetry/*`） | **`0 字节`**（`/items/[id]` 仅 `1.4 kB`，`/share/[slug]` 仅 `610 B`） | `0 字节` |

### `k6` 基准压测与实时 Go `pprof` 剖析

| 压测项 | 负载场景 | 实测吞吐 | 延迟（P50 / P95 / P99） | 核心验证 |
| :--- | :--- | :--- | :--- | :--- |
| **双语混合检索**（`k6`） | 4 VUs、85 条资产、14 条中英查询（`:8080/api/v1/search`） | **`14.94 QPS`**（526 次） | **`200.09` / `226.42` / `239.11 ms`**（Go 服务端 P50 `195 ms`） | **`100.0%` `mode=hybrid`**，`0.00%` 错误率 |
| **SHA-256 秒传预检**（`k6`） | 10 VUs、每次 20 条哈希（`/direct/v1/ingest/check-hash`） | **`1,158.17 QPS`**（`23,163` 哈希/秒） | **`6.30` / `21.85` / `35.02 ms`** | 命中 `138,980` 条，错误率 `0.00%` |
| **网页批量录入 + Lua 限流**（`k6`） | 220 次并发（30 唯一 + 去重 + 突发超 `180/min`） | — | **`7.96` / `16.24` / `17.79 ms`** | `30` 条 `202` + `150` 条 `200` 去重 + `40` 条 `429`（含 `Retry-After`），`0` 异常 |
| **热点 URL `singleflight`**（`-race`） | 50 并发相同热点 URL（含不同 `utm_*` 参数） | `50 -> 1` 次回源 | 总耗时 **`81 ms`**（上游 RTT `80 ms`） | 削减 `98%` 回源流量，XSS 已清洗 |
| **并发 PNG 上传 + 缩略图**（`pprof`） | 10 并发上传 2,230 张唯一 `1280x720` PNG（`THUMB_WORKERS=4`） | **`100.98 QPS`**（0 错误） | **`98.45` / `121.55` / `132.31 ms`** | 峰值堆 **`51.55 MB`** → 排空后 **`6.18 MB`**；排空后仅 **`18`** 协程（零泄漏）；GC CPU `0.76%` |

### Python 2C4G ONNX 内存工程调优（`services/py-intel`）

| 优化项 | 优化前 | 优化后 | 收益 |
| :--- | :--- | :--- | :--- |
| 分词器内存（E5 + SigLIP 2 合计） | `559 MB` 峰值（`tokenizer.json`，磁盘 `50 MB`） | **`83.7 MB`**（原生 `sentencepiece` `.model`，磁盘 `9.3 MB`） | **峰值直降 `475 MB`**，Token ID 100% 逐位一致 |
| 8x 并发 `2560x1440` 峰值 RSS | `1572.4 MB`（突破 `1536 MiB` 限额触发 OOM） | **`1046–1099 MB`**（pytest）/ **`~945 MB`**（独立进程） | 稳居 `1536 MiB` 安全线内 |
| 10 分钟空闲卸载（`spawn` + `os._exit(0)`） | `688.0 MB` 残留（glibc arena 不归还） | **`< 5 ms` 瞬时回收 `913.1 MB`** | 父进程回落至 `36.9–51.4 MB` RSS |
| `deploy-py-intel` 镜像体积 | `1.64 GB` 解压（OverlayFS `chown` 重复层） | **`198.4 MiB`** 压缩拉取（`574 MB` 解压） | 零 PyTorch、零内置权重 |

---

## 30 秒一键启动

前置依赖仅需 Docker Engine + Docker Compose v2（`docker compose`）。`deploy/install.sh` 严格幂等：首次运行自动以 `0600` 权限生成强随机密钥，重复执行永不覆盖已有密钥。

```bash
git clone https://github.com/faleriver/recallvault.git
cd recallvault

# 1. 默认 2C4G 单机部署（监听 http://localhost:8080）
./deploy/install.sh
# -> 浏览器打开 http://localhost:8080/setup 完成首次管理员初始化
#    （支持一键导入 80 条中英双语 Demo 数据立即体验）

# 2. 免登录公开体验沙盒模式（自动预装 80 条中英双语数据）
./deploy/install.sh --demo

# 3. 水平集群拆分（go-gateway + 2x go-worker）并开启 Jaeger OTLP 链路追踪（:16686）
./deploy/install.sh --cluster --observability
```

---

## `recall-agent` 与浏览器扩展快速上手

1. 登录 RecallVault 后进入 **设置（`/settings`）**，创建一枚可吊销的个人访问令牌（`rv_pat_...`）。

### 本地截图目录守护进程（`recall-agent`）

```bash
# 一键交叉编译三平台纯静态二进制（6.3-6.9 MB，无 CGo/libc 依赖）
make build-agent

# 方式一：环境变量直接启动
RECALL_SERVER_URL=http://localhost:8080 \
RECALL_PAT=rv_pat_your_token_here \
RECALL_WATCH_DIR=~/Pictures/Screenshots \
  ./services/go-core/bin/recall-agent-linux-amd64

# 方式二：生成 0600 配置文件模板（~/.config/recall-agent/config.json）
./services/go-core/bin/recall-agent-linux-amd64 --init-config --watch-dir ~/Pictures/Screenshots
```

守护进程监控目录新增 `.png`/`.jpg`/`.webp` 截图，经 `500 ms` 写防抖与文件稳定性校验后，流式计算 SHA-256 先走 `/direct/v1/ingest/check-hash` 秒传跳过，再通过 `io.Pipe` 恒定内存直传 Go。如需补传历史截图，追加 `--scan-existing`。

### Manifest V3 浏览器扩展（`apps/extension`）

- **Chrome / Edge / Brave**：打开 `chrome://extensions` → 开启 **开发者模式** → **加载已解压的扩展程序** → 选择 `apps/extension/`。
- **Firefox（121+）**：打开 `about:debugging#/runtime/this-firefox` → **临时载入附加组件** → 选择 `apps/extension/manifest.json`。
- 点击工具栏 **RecallVault Clipper** 图标，填入自托管地址（`http://localhost:8080`）与 `rv_pat_` 令牌，按需授予该单一来源权限并点击 **Test Connection**；随后在任意已登录网页按 **`Alt+S`** 即可将当前渲染 DOM 快照直传归档。

---

## 架构决策文档（ADRs）

| 编号 | 主题 |
| :--- | :--- |
| [ADR-001](./docs/adr/001-three-runtime-boundaries-and-control-data-split.md) | 三运行时物理边界与控制面/数据面分离（Next.js vs Go vs Python、Caddy `/direct/*`、30s/15m 短票机制） |
| [ADR-002](./docs/adr/002-pgvector-and-valkey-streams-over-milvus-kafka.md) | 为何选择 PG16 `pgvector`（独立只读事务 `iterative_scan`、纯 Go CJK 分词、SigLIP 2 RRF）与 Valkey Streams 替代 Milvus/Kafka |
| [ADR-003](./docs/adr/003-single-binary-dual-mode-and-zero-overhead-observability.md) | 纯 Go `CGO_ENABLED=0` 单二进制双模部署与默认 Noop 零开销 OpenTelemetry + 隔离 `pprof` |
| [ADR-004](./docs/adr/004-pure-go-media-and-isolated-onnx-memory-engineering.md) | 纯 Go JPEG 缩略图、静态采集端与 Python 2C4G 进程隔离 ONNX 内存工程 |

---

## Non-Goals（明确不做的事）

为保持 2C4G 自托管的轻量、隐私与可运维性，RecallVault 明确拒绝以下方向：

- **默认不引入重型分布式组件**：核心设施严格限定为 PostgreSQL 16（`pgvector`）、Valkey 8 与 Caddy 2，不引入 Kafka、Elasticsearch、Milvus 或 MinIO。
- **不引入 PyTorch/CUDA 膨胀镜像与外部商业大模型 API**：零云端 AI 外发、零遥测上报，生产镜像不打包 PyTorch 或任何模型权重。
- **不触碰操作系统无障碍/录屏监控 API**：绝不后台监听或自动截屏；所有录入均由用户显式触发（`Ctrl+V`、`Alt+S`、拖拽或指定截图目录）。
- **绝不使用 CGo 视觉/编解码库**：`server` 与 `recall-agent` 强制 `CGO_ENABLED=0`，确保零跨平台编译痛点与最小原生漏洞面。
- **不做多人实时协同富文本编辑器**：定位为高速离线归档与多模态检索库，而非 Notion / Google Docs 类 CRDT 协同文档工具。

---

## 本地开发与全仓校验

```bash
make dev-deps-up   # 启动本地 PostgreSQL 16 (pgvector) + Valkey 8
make proto         # 校验 intel.proto 并重新生成 Go + Python gRPC 代码
make build-go      # 编译 CGO_ENABLED=0 纯静态 server 与 recall-agent
make check         # 全仓门禁：buf + Go lint/race + Python ruff/pytest + Web typecheck/lint/build + 扩展测试
```

## 开源协议

基于 [MIT License](./LICENSE) 开源。
