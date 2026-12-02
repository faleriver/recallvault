# `pgvector` HNSW Scale-Out Benchmark (10k → 100k Vectors on 2C4G)

While RecallVault's live `k6` search suite runs on the 85-item demo corpus, a common architectural question is: **how does filtered `pgvector 0.8.7` HNSW (`SET LOCAL hnsw.iterative_scan = 'relaxed_order'`) behave as a vault grows to 10,000, 50,000, and 100,000 vectors inside a 2C4G container (`384 MiB` PostgreSQL cap, `shared_buffers=128MB`, `maintenance_work_mem=64MB`)?**

This benchmark inserts unit-normalized clustered 384-dim vectors (32 semantic clusters, $\sigma = 0.05$, 10 tenants = **10% filter selectivity**) into an isolated temporary schema (`bench_scale_tmp`, dropped immediately after completion), builds the exact production HNSW index (`m = 16, ef_construction = 64, vector_cosine_ops`), and measures real build time, relation size, filtered/unfiltered query latencies (100 queries each), and `Recall@10` against exact sequential scan (20 queries).

## Measured Scale Inflection Points (`results.json`)

| Scale (384d Vectors) | COPY Load | HNSW Build | Table Size | HNSW Index Size | Unfiltered P50 / P95 | **Filtered (10% tenant) P50 / P95 / P99** | **Filtered Recall@10** | Physical Bottleneck Regime |
| ---: | ---: | ---: | ---: | ---: | :---: | :---: | :---: | :--- |
| **10,000** | `0.09 s` | **`0.67 s`** | `16.0 MiB` | **`19.5 MiB`** | `0.33` / `0.64 ms` | **`0.64` / `0.96` / `1.17 ms`** | **`96.5%`** | **In-RAM sweet spot**: HNSW fits inside both `maintenance_work_mem` (`64 MB`) and `shared_buffers` (`128 MB`) |
| **50,000** | `0.39 s` | `12.82 s` | `78.5 MiB` | **`97.7 MiB`** | `1.50` / `3.13 ms` | **`4.10` / `7.81` / `11.11 ms`** | **`90.5%`** | **Build spill**: HNSW (`97.7 MiB`) > `maintenance_work_mem` (`64 MB`) → 19× slower index build; hot graph still largely cached in `shared_buffers` → `11.1 ms` P99 |
| **100,000** | `1.39 s` | `87.46 s` | `156.5 MiB` | **`195.3 MiB`** | `1.57` / `1.96 ms` | **`53.03` / `62.05` / `63.83 ms`** | **`86.5%`** | **Buffer-pool cliff**: HNSW (`195.3 MiB`) > `shared_buffers` (`128 MB`) & total (`352 MiB`) approaches `384 MiB` cap → 5.7× filtered P99 jump |

## Takeaways for Capacity Planning (2C4G vs. Scale-Out)

1. **Personal / Homelab Scale (`< 50,000` fragments)**: Single-node `pgvector 0.8.7` delivers **`< 12 ms` filtered P99** and **`> 90%` Recall@10** inside `384 MiB` PostgreSQL RAM—completely eliminating any need for Milvus/Qdrant.
2. **Power-User / Small-Team Inflection (`50,000–100,000` vectors)**: Once the HNSW graph exceeds `shared_buffers` (`128 MB`), filtered iterative scans cross page-cache boundaries (`63.8 ms` P99), while unfiltered scans stay at `1.96 ms`. First mitigation is vertical (`shared_buffers >= 512MB`, `maintenance_work_mem >= 256MB`, `halfvec` fp16 storage cutting HNSW RAM in half); beyond `200k–500k` vectors, migrate vector search to Qdrant/Milvus via Go Worker outbox (see [ADR-002](../../docs/adr/002-pgvector-and-valkey-streams-over-milvus-kafka.md)).

## Reproduction

```bash
PG_IP=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' deploy-postgres-1)
cd services/go-core && go run ./cmd/bench pgvector-scale \
  --db "postgres://recall:recall_dev_pass@${PG_IP}:5432/recall?sslmode=disable" \
  --sizes 10000,50000,100000 \
  --out ../../benchmarks/scale/results.json
```
