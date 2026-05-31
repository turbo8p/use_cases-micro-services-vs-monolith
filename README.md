# Monolith vs Microservices — Hands-On Performance Experiment

A runnable demo comparing a **Go monolith** and **Go microservices** across 7 performance/operational experiments using the same commerce domain.

## Architecture

```
Commerce Domain: User, Product, Order, Payment, Notification

Checkout flow:
  POST /checkout
    → validate user
    → get product
    → create order
    → process payment  ← the hotspot in most experiments
    → publish Kafka event (OrderCreated)
    ← notification-service consumes event
```

### Version A — Monolith
Single Go process, shared DB pool, shared CPU/memory/goroutines.

```
client ──► monolith:8080
              ├── /users/*
              ├── /products
              ├── /checkout
              └── notification consumer (goroutine)
```

### Version B — Microservices
Separate Go services, Kong API Gateway, isolated DB pools.

```
client ──► Kong:8000
              ├── /users/*        → user-service:8081
              ├── /products/*     → product-service:8082
              ├── /checkout       → order-service:8083
              │       ├── calls user-service (HTTP or gRPC)
              │       ├── calls product-service (HTTP or gRPC)
              │       └── calls payment-service:8084 (HTTP or gRPC)
              └── notification-service:8085 (Kafka consumer)
```

---

## Prerequisites

- Docker & Docker Compose v2
- [k6](https://k6.io/docs/getting-started/installation/) (`brew install k6` on macOS)
- Make

---

## Quick Start

> **Observability runs as a separate, persistent stack.** Start it once — Prometheus and Grafana keep running across app stack restarts so you never lose historical data.

```bash
# 1. Start observability (once — keep it running)
make observability-up

# 2. Start an app stack
make monolith-up

# 3. Run a test
make test-baseline-monolith

# 4. Switch to microservices — dashboards keep all history
make down
make microservices-up
make test-baseline-microservices

# 5. Stop only the app stack; Prometheus/Grafana stay up
make down
```

---

## Observability Stack

Prometheus and Grafana live in their own compose file (`docker-compose.observability.yml`) so they survive app stack restarts and retain historical data across experiments.

### Commands

| Command | Description |
|---------|-------------|
| `make observability-up` | Start Prometheus + Grafana + cAdvisor |
| `make observability-down` | Stop observability stack (data preserved) |
| `make observability-reset` | Stop, wipe all data, restart fresh |
| `make down-all` | Remove everything — all stacks, volumes, network |

### URLs

| URL | Purpose |
|-----|---------|
| http://localhost:9090 | Prometheus (30-day retention) |
| http://localhost:3000 | Grafana — admin / admin |
| http://localhost:6060/debug/pprof | pprof CPU/heap profiles (monolith only) |
| http://localhost:8001 | Kong Admin API (microservices only) |

### Grafana Dashboards

Three dashboards are provisioned automatically from `infra/grafana/provisioning/dashboards/` — they reappear after any restart.

| Dashboard | Contents |
|-----------|----------|
| **Monolith — Overview** | HTTP request rate / latency / errors, DB connection pool, Go runtime |
| **Microservices — Overview** | Per-service HTTP rate / latency / errors, DB pool per service, checkout detail, Go runtime |
| **Infrastructure** | Container CPU/RAM (cAdvisor), PostgreSQL connections / throughput / cache / locks |

### How it works

All three stacks share the Docker network `demo-net`. Prometheus uses a single combined scrape config (`prometheus-all.yml`) that targets both monolith and microservice endpoints — unreachable targets are silently skipped, so switching stacks requires no config change.

```
demo-net
  ├── observability stack  (always up)
  │     ├── prometheus:9090  ← scrapes all targets on demo-net
  │     ├── grafana:3000
  │     └── cadvisor:8080
  ├── monolith stack        (up during monolith experiments)
  │     ├── monolith:8080
  │     └── postgres-exporter:9187
  └── microservices stack   (up during microservices experiments)
        ├── order-service:8083
        ├── payment-service:8084
        ├── user-service:8081
        ├── product-service:8082
        ├── notification-service:8085
        └── postgres-exporter:9187
```

---

## Stacks

| File | Contains | Lifecycle |
|------|----------|-----------|
| `docker-compose.observability.yml` | Prometheus, Grafana, cAdvisor | Start once, keep running |
| `docker-compose.monolith.yml` | postgres, kafka, monolith, postgres-exporter | Start per experiment |
| `docker-compose.microservices.yml` | postgres, kafka, 5 services, Kong, postgres-exporter | Start per experiment |

All stacks share the Docker network `demo-net`, allowing Prometheus to scrape whichever app stack is currently running.

---

## Observability

| URL | Purpose |
|-----|---------|
| http://localhost:9090 | Prometheus (30-day retention) |
| http://localhost:3000 | Grafana — admin / admin |
| http://localhost:6060/debug/pprof | pprof CPU/heap profiles (monolith only) |
| http://localhost:8001 | Kong Admin API (microservices only) |

### Grafana Dashboards

| Dashboard | Contents |
|-----------|----------|
| **Monolith — Overview** | HTTP request rate/latency/errors, DB connection pool, Go runtime |
| **Microservices — Overview** | Per-service HTTP rate/latency/errors, DB pool per service, checkout detail, Go runtime |
| **Infrastructure** | Container CPU/RAM (cAdvisor), PostgreSQL connections/throughput/cache/locks |

### Useful Prometheus queries

```promql
# Per-service request rate
rate(order_http_requests_total[1m])

# Checkout p95 latency (monolith)
histogram_quantile(0.95, sum(rate(monolith_http_request_duration_seconds_bucket{path="/checkout"}[1m])) by (le))

# DB connections in use
order_db_in_use_connections
monolith_db_in_use_connections

# Goroutines
go_goroutines{job="monolith"}
```

### pprof CPU profile (monolith)

```bash
go tool pprof http://localhost:6060/debug/pprof/profile?seconds=30
```

---

## Experiments

### Experiment 0 — Cross-Domain Invocation Cost

Measure the baseline overhead of function call vs HTTP vs gRPC.

```bash
make test-invocation-monolith    # in-process function call
make test-invocation-ms-http     # HTTP hop
make test-invocation-ms-grpc     # gRPC hop
```

**Expected:** in-process ~0ms, HTTP ~1-3ms, gRPC ~0.5-1ms.

---

### Experiment 1 — Baseline

Compare normal latency and throughput (70% products, 20% users, 10% checkout).

```bash
make monolith-up
make test-baseline-monolith

make down && make microservices-up
make test-baseline-microservices
```

**Expected:** Monolith slightly lower p50/p95 (no inter-service network hops).

---

### Experiment 2 — Payment CPU Hotspot

One heavy module degrades the whole monolith.

```bash
make test-payment-cpu-monolith
make test-payment-cpu-microservices
```

**Expected:** In monolith, product/user endpoints slow down as payment CPU steals goroutine scheduling time. In microservices, only checkout/payment slows — product and user stay fast.

---

### Experiment 3 — Payment Slow Dependency

Artificial payment delay shows goroutine/pool contention.

```bash
DELAY_MS=300  make test-payment-delay-monolith
DELAY_MS=300  make test-payment-delay-microservices

DELAY_MS=1000 make test-payment-delay-monolith
DELAY_MS=1000 make test-payment-delay-microservices
```

**Expected:** Monolith goroutines pile up waiting for payment, slow-polluting `/products`. Microservices isolate the delay.

---

### Experiment 4 — DB Connection Pool Contention

Small shared pool in monolith hurts unrelated endpoints.

```bash
POOL=5 make test-db-contention-monolith   # shared 5-connection pool
make test-db-contention-microservices     # each service has its own pool
```

**Expected:** In monolith, `GET /products` and `GET /users` wait for connections held by checkout/payment. In microservices, each service's pool is isolated.

---

### Experiment 5 — Failure Isolation

```bash
MODE=error make test-failure-monolith
MODE=error make test-failure-microservices

# Payment panics — kills the monolith process entirely
MODE=panic make test-failure-monolith
MODE=panic make test-failure-microservices
```

**Expected:** A payment panic kills the entire monolith. In microservices, only payment-service restarts; product-service and user-service stay healthy.

---

### Experiment 6 — Independent Scaling

```bash
REPLICAS=3 make test-scaling-monolith        # scale ALL domains
REPLICAS=3 make test-scaling-microservices   # scale ONLY payment-service
make docker-stats
```

**Expected:** Monolith must scale every module. Microservices can target only the bottleneck.

---

### Experiment 7 — Transaction Atomicity

Demonstrates the complexity gap between a SQL transaction (monolith) and an orchestration-based Saga (microservices).

```bash
# Monolith without tx — orphaned 'pending' rows on payment failure
make test-tx-monolith-none

# Monolith with SQL transaction — zero orphaned rows
make test-tx-monolith-sqltx

# Microservices Saga — 'cancelled' orders, 'compensated' in saga_log
make test-tx-microservices
```

**Transaction complexity scorecard:**

| Dimension | Monolith (sql_tx) | Microservices (Saga) |
|-----------|-------------------|----------------------|
| Lines of code | ~15 | ~150 |
| Atomicity guarantee | ACID (full rollback) | None — eventual consistency |
| Failure handling | Automatic `Rollback()` | Explicit state machine + compensations |
| Ghost payment possible? | No | Yes |
| Extra infrastructure | None | `saga_log` table + orchestrator |

---

## Environment Variables Reference

| Variable | Default | Description |
|----------|---------|-------------|
| `PAYMENT_MODE` | `normal` | `normal` \| `cpu_heavy` |
| `PAYMENT_DELAY_MS` | `0` | Artificial payment delay (ms) |
| `PAYMENT_FAILURE_MODE` | `none` | `none` \| `error` \| `panic` \| `timeout` |
| `TRANSACTION_MODE` | `none` | `none` \| `sql_tx` (monolith only) |
| `COMM_MODE` | `http` | `http` \| `grpc` (microservices order-service) |
| `DB_MAX_OPEN_CONNS` | `40` (monolith), `10` (per service) | Max open DB connections |
| `DB_MAX_IDLE_CONNS` | `15` (monolith), `5` (per service) | Max idle DB connections |

---

## Project Structure

```
.
├── monolith/                    # Single Go service
│   ├── cmd/server/main.go
│   └── internal/
│       ├── checkout/            ← saga-free tx via context propagation
│       ├── db/                  ← transactor.go, metrics.go
│       ├── domain/              ← interfaces + Transactor
│       ├── middleware/          ← HTTP metrics (Prometheus)
│       ├── order/
│       ├── payment/
│       ├── product/             ← in-process cache (5s TTL)
│       └── user/
├── microservices/               # 5 independent Go services
│   ├── user-service/
│   ├── product-service/
│   ├── order-service/           ← orchestrator.go (Saga)
│   ├── payment-service/
│   └── notification-service/
├── infra/
│   ├── postgres/migrations/     ← 001_schema, 002_seed, 003_saga_log
│   ├── kong/kong.yml            ← DB-less declarative config
│   ├── prometheus/
│   │   ├── prometheus-all.yml   ← combined scrape config (observability stack)
│   │   ├── prometheus.yml       ← monolith only (legacy)
│   │   └── prometheus-microservices.yml  ← microservices only (legacy)
│   └── grafana/provisioning/
│       ├── dashboards/
│       │   ├── monolith.json
│       │   ├── microservices.json
│       │   └── infrastructure.json
│       └── datasources/
├── k6/
│   ├── scripts/config.js
│   └── scenarios/               ← 00–07 experiment scripts
├── scripts/scorecard.sh
├── Makefile
├── docker-compose.observability.yml  ← Prometheus + Grafana (persistent)
├── docker-compose.monolith.yml
├── docker-compose.microservices.yml
├── ANALYSIS_GUIDE.md
└── RESULT_TEMPLATE.md
```
