<div align="center">

# RecallVault

**隐私优先、零手动整理的个人碎片记忆库与防腐离线知识归档系统。**

专为 **2C4G 单机自托管** 工程化打磨：`docker compose up -d` 启动仅 **6.5 秒**、全栈镜像压缩拉取仅 **486.5 MiB**、默认待机内存 **153.8 MiB**，支持纯离线运行，零外部商业大模型 API 依赖。

[English](./README.md) | **简体中文**

[![CI](https://github.com/faleriver/recallvault/actions/workflows/ci.yml/badge.svg)](https://github.com/faleriver/recallvault/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/faleriver/recallvault?include_prereleases&label=Release)](https://github.com/faleriver/recallvault/releases)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](./LICENSE)
[![Go Pure Static](https://img.shields.io/badge/Go-CGO__ENABLED%3D0-00ADD8.svg)](./services/go-core)
[![Python 3.12 ONNX CPU](https://img.shields.io/badge/Python-3.12%20ONNX%20CPU-3776AB.svg)](./services/py-intel)
[![Next.js 15 App Router](https://img.shields.io/badge/Next.js-15%20App%20Router-000000.svg)](./apps/web)

</div>

---

## 界面实拍

<p align="center">
  <img src="./docs/assets/vault-dark-masonry.png" alt="RecallVault 黑曜石暗黑工作台 — 虚拟瀑布流、自动主题与 12 周活动热力图" width="100%" />
</p>

<table>
  <tr>
    <td width="50%">
      <img src="./docs/assets/cmdk-hybrid-search.png" alt="Cmd+K 中英双语多模态混合检索" />
      <p align="center"><sub><b>Cmd+K 双语多模态检索</b> — 四路信号融合（<code>FTS</code> / <code>Semantic</code> / <code>Visual</code> / <code>OCR</code>），热查询 LRU 缓存 <code>2 ms</code> 命中</sub></p>
    </td>
    <td width="50%">
      <img src="./docs/assets/quick-preview-drawer.png" alt="右侧抽屉非破坏性快览与 RapidOCR 提取" />
      <p align="center"><sub><b>右侧抽屉式无损快览</b> — 原图灯箱放大、RapidOCR 一键复制，<code>← / →</code> 连续切换不丢失滚动位置</sub></p>
    </td>
  </tr>
  <tr>
    <td width="50%">
      <img src="./docs/assets/reader-light-shiki.png" alt="温润档案纸浅色阅读器与 Aa 排版控制" />
      <p align="center"><sub><b>防失效归档阅读器（浅色主题）</b> — RSC 服务端 Shiki 高亮（客户端 <code>0 字节</code>泄漏）、<code>Aa</code> 排版弹层与阅读进度条</sub></p>
    </td>
    <td width="50%">
      <img src="./docs/assets/login-mascot-stage.png" alt="交互式光标追踪吉祥物登录界面" />
      <p align="center"><sub><b>自托管登录交互舞台</b> — 60fps 跟随鼠标小人、Argon2id 口令与 HttpOnly 会话（零 <code>localStorage</code> Token）</sub></p>
    </td>
  </tr>
</table>

---

## 核心特性

- **零摩擦多通道采集**：支持全局 `Ctrl+V` 剪贴板截图/网址录入、`N` 键快速 Markdown 笔记、文件夹批量拖拽（Web Worker 离线 SHA-256 预检秒传）、Netscape `bookmarks.html` 书签导入、三平台纯静态 **`recall-agent`** 截图守护进程（`6.3–6.9 MB`，零 libc 依赖），以及最小权限 **Manifest V3 浏览器扩展**（`Alt+S` 捕获登录墙后已渲染 DOM 快照）。
- **中英双语多模态 `Cmd+K` 混合检索**：三路并行召回——PostgreSQL GIN 全文检索（纯 Go CJK 二元切词 + 代码标识符拆分）、`multilingual-e5-small` 384 维语义向量、`SigLIP 2` 768 维跨模态视觉向量；采用经 40 条双语离线 IR 消融实验验证的**模态归一化 RRF（`k = 60`）**消除稀疏模态偏置，搭配有界 LRU+TTL 查询向量缓存（重复查询 `56 ms → 2 ms`）与 `380 ms` 冷模型 FTS 优雅降级。
- **零手动整理自动聚类与三视图工作台**：无监督 `HDBSCAN` 自动归纳双语主题并通过 SSE 实时推送；支持 60fps 虚拟滚动 **瀑布流 / 网格 / 列表（`1/2/3`）** 瞬切、侧边栏 12 周活动热力图与 `?` 快捷键矩阵。
- **防链接腐烂归档与 404 巡检**：服务端清洗保存网页快照，Next.js RSC + Shiki 代码高亮（CI 门禁强制客户端 **0 字节**泄漏）；低优先级反腐巡检内置 SSRF 防护与 `403`/`429` WAF 防误报状态机；公开合集页配纯离线中英 `next/og` 卡片。
- **纵深安全与单二进制集群拆分**：单一 `CGO_ENABLED=0` Go 二进制支持 `--mode=all` 与 `--mode=gateway` + 多 `--mode=worker` 集群拆分；具备 Caddy CSP 安全头、BFF CSRF 源站校验中间件、生产 `SESSION_SECRET` 强拒绝启动、登录按 IP 防爆破限流、内网 Prometheus `/metrics` 及按需 OpenTelemetry 链路追踪（详见 [SECURITY.md](./SECURITY.md)）。

---

## 系统架构与流量分流

```mermaid
flowchart LR
    Browser["浏览器工作台 / Cmd+K / Ctrl+V / N"] --> Caddy["Caddy 2 边缘入口 (:8080, CSP 安全头)"]
    Agent["recall-agent (6.3-6.9 MB 纯静态)"] -->|Bearer rv_pat_| Caddy
    Ext["MV3 浏览器扩展 (Alt+S 登录态 DOM)"] -->|Bearer rv_pat_| Caddy

    Caddy -->|"/* (控制面、CSRF 校验与 RSC)"| Web["Next.js 15 App Router (apps/web)"]
    Caddy -->|"/direct/* (直传 / 缩略图 / SSE)"| Go["Go 核心数据面 (CGO_ENABLED=0)"]

    Web -->|"X-Internal-Secret JSON + 30s 短票"| Go
    Go -->|"PG16 pgvector 0.8.7 (FTS + HNSW)"| PG[("PostgreSQL 16")]
    Go -->|"Streams 双优先级队列 / Lua 限流 / Pub/Sub"| Valkey[("Valkey 8")]
    Go -->|"内容寻址原件与 480px JPEG 缩略图"| Disk[("本地卷存储")]
    Go -->|"内网 gRPC (32 MiB 上限, W3C traceparent)"| Py["Python 3.12 ONNX 计算池 (services/py-intel)"]
    Py -->|"spawn 隔离进程 (os._exit 秒级回收)"| Models["RapidOCR + E5-Small + SigLIP 2 + HDBSCAN"]
```

---

## 实测资源、检索质量与规模扩展数据

以下全部指标均来自本仓库真实容器压测与实机剖析，无任何手写估算。完整原始数据与一键复现命令见 [benchmarks/README.md](./benchmarks/README.md)。

### 1. 离线检索质量评测与消融实验（[benchmarks/eval/](./benchmarks/eval/)）

直接复用生产分词器、`pgvector` SQL、`py-intel` 编码器与 RRF 排序器，在 85 条双语生产资产上评测 **40 条人工标注查询**（精确代码报错 / 中文语义改写 / 跨语言检索 / 视觉截图各 10 条）：

| 检索方案 | Hit@1 | Recall@5 | Recall@10 | MRR@10 | nDCG@10 | 核心结论 |
| :--- | :---: | :---: | :---: | :---: | :---: | :--- |
| `fts_only`（PG GIN CJK 二元分词） | `0.250` | `0.225` | `0.225` | `0.250` | `0.231` | 精确报错强（`0.923`），语义改写与跨语言为 `0` |
| `siglip2_visual_only`（768d SigLIP 2） | `0.175` | `0.325` | `0.369` | `0.254` | `0.262` | 专精纯视觉截图召回（视觉类 `0.613`） |
| `e5_text_only`（384d E5-Small） | `0.550` | `0.819` | `0.865` | `0.687` | `0.726` | 语义与跨语言能力强，视觉首位命中偏弱（`0.300`） |
| `fts_plus_e5`（无视觉通道） | `0.575` | `0.819` | `0.865` | `0.700` | `0.739` | 代码报错 `1.000`，缺少视觉信号增益 |
| 朴素三路加性 RRF（*修复前基线*） | `0.575` | `0.538` | `0.617` | `0.597` | `0.576` | 暴露稀疏模态偏置（中文改写 `nDCG` 从 `0.771` 跌至 `0.167`） |
| **`hybrid_rrf_all`（生产模态归一化 RRF，`k=60`）** | **`0.650`** | **`0.792`** | **`0.856`** | **`0.745`** | **`0.765`** | **综合 `Hit@1` / `MRR@10` / `nDCG@10` 全面最优**（代码 `0.992`、视觉 `0.943`、中文 `0.712`） |

### 2. `pgvector` HNSW 10k → 100k 向量规模压测（[benchmarks/scale/](./benchmarks/scale/)）

在 2C4G 生产配置的 **PostgreSQL 16（`pgvector 0.8.7`、`384 MiB` 容器上限、`shared_buffers=128MB`、`maintenance_work_mem=64MB`）** 中独立临时 Schema 实测（384 维聚类向量、10 租户 **10% 过滤选择率**、`SET LOCAL hnsw.iterative_scan = 'relaxed_order'`）：

| 向量规模（384d） | HNSW 索引体积 | 构建耗时 | 无过滤 P95 | **10% 过滤查询 P50 / P95 / P99** | **过滤 Recall@10** | 物理瓶颈区间 |
| ---: | ---: | ---: | ---: | :---: | :---: | :--- |
| **10,000** | `19.5 MiB` | `0.67 s` | `0.64 ms` | **`0.64` / `0.96` / `1.17 ms`** | **`96.5%`** | 全量常驻 `maintenance_work_mem` 与 `shared_buffers` |
| **50,000** | `97.7 MiB` | `12.82 s` | `3.13 ms` | **`4.10` / `7.81` / `11.11 ms`** | **`90.5%`** | 构建溢出 `64 MB`；热态过滤检索 P99 仍 `< 12 ms` |
| **100,000** | `195.3 MiB` | `87.46 s` | `1.96 ms` | **`53.03` / `62.05` / `63.83 ms`** | **`86.5%`** | 索引超 `shared_buffers=128MB`——实测迁移至 `halfvec` / Qdrant 拐点 |

### 3. 部署资源、压测与内存剖析基线

| 指标 | 实测值 | 核心说明 |
| :--- | :--- | :--- |
| 冷启动耗时 / 6 镜像总压缩拉取 | **`6.5 秒`** / **`486.5 MiB`** | `go-core` 10.2 / `valkey` 16.6 / `caddy` 23.6 / `web` 84.6 / `pgvector` 153.1 / `py-intel` 198.4 MiB |
| 默认待机内存 / 全热态活跃内存 | **`153.8 MiB`** / **`1.04 GiB`** | 6 容器总计，稳居 2C4G 安全线内 |
| 浏览器 JS 泄漏（`shiki` / `OTel`） | **`0 字节`** | CI 自动化门禁（`/items/[id]` `4.92 kB`、`/share/[slug]` `677 B`） |
| 双语混合检索（`k6` 4 VUs / 526 次） | **`14.94 QPS`**，P50 **`200.09 ms`** | `100%` `mode=hybrid`，0 错误；查询向量 LRU 缓存命中仅 **`2 ms`** |
| SHA-256 秒传预检（`k6` 10 VUs） | **`1,158.17 QPS`**（`23,163` 哈希/秒） | P50 `6.30 ms` / P99 `35.02 ms`，0 错误 |
| 热点 URL `singleflight`（`-race`） | `50 -> 1` 次上游回源（削减 `98%`） | 总耗时 `81 ms`（上游 RTT `80 ms`），XSS 清洗通过 |
| 并发 PNG 上传 + 缩略图（`pprof`） | **`100.98 QPS`**（2,230 张 `1280x720`） | 峰值堆 `51.55 MB` → 排空后 `6.18 MB`；排空后仅 `18` 协程（零泄漏）；GC CPU `0.76%` |
| Python 2C4G ONNX 内存优化 | 分词器直降 **`-475 MB`**（`559 → 83.7 MB`） | `spawn` + `os._exit(0)` **`< 5 ms`** 回收 **`913.1 MB`** |

---

## 30 秒一键启动

```bash
git clone https://github.com/faleriver/recallvault.git
cd recallvault

# 1. 默认 2C4G 单机部署（自动生成 0600 随机强密钥，监听 http://localhost:8080）
./deploy/install.sh

# 2. 免登录公开体验沙盒模式（自动预装 80 条中英双语数据）
./deploy/install.sh --demo

# 3. 水平集群拆分（go-gateway + 2x go-worker）并开启 Jaeger OTLP 链路追踪（:16686）
./deploy/install.sh --cluster --observability
```

---

## 架构决策文档与工程规范

| 文档 | 内容 |
| :--- | :--- |
| [ADR-001](./docs/adr/001-three-runtime-boundaries-and-control-data-split.md) | 三运行时物理边界与控制面/数据面分离（Next.js vs Go vs Python、Caddy `/direct/*`、30s/15m 短票） |
| [ADR-002](./docs/adr/002-pgvector-and-valkey-streams-over-milvus-kafka.md) | PG16 `pgvector`（独立只读事务 `iterative_scan`、纯 Go CJK 分词、模态归一化 RRF、100k 规模拐点）与 Valkey Streams |
| [ADR-003](./docs/adr/003-single-binary-dual-mode-and-zero-overhead-observability.md) | 纯 Go `CGO_ENABLED=0` 单二进制双模部署、内网 Prometheus `/metrics`、零开销 OTel 与隔离 `pprof` |
| [ADR-004](./docs/adr/004-pure-go-media-and-isolated-onnx-memory-engineering.md) | 纯 Go JPEG 缩略图、静态采集端与 Python 2C4G 进程隔离 ONNX 内存工程 |
| [SECURITY.md](./SECURITY.md) / [CONTRIBUTING.md](./CONTRIBUTING.md) | 安全威胁模型、CSP/CSRF/SSRF 纵深防御与贡献规范 |

---

## 本地开发与全仓 CI 门禁

GitHub Actions 每次推送均挂载真实 `pgvector/pgvector:pg16` + `valkey/valkey:8-alpine` 服务容器运行全量集成测试与 `-race` 覆盖率、`golangci-lint`、`govulncheck`、Python `ruff`/`pytest`、Next.js `vitest`/`build`/0 字节泄漏门禁、`buf lint` 与扩展单测：

```bash
make dev-deps-up   # 启动本地 PostgreSQL 16 (pgvector) + Valkey 8
make proto         # 校验 intel.proto 并重新生成 Go + Python gRPC 代码
make build-go      # 编译 CGO_ENABLED=0 纯静态 server 与 recall-agent
make check         # 全仓门禁
```

## 开源协议

基于 [MIT License](./LICENSE) 开源。
