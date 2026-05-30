# Monolith vs Microservices — Hands-On Performance Experiment

A runnable demo comparing a **Go monolith** and **Go microservices** across 6 performance/operational experiments using the same commerce domain.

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
              │       ├── calls user-service (HTTP)
              │       ├── calls product-service (HTTP)
              │       └── calls payment-service:8084 (HTTP)
              └── notification-service:8085 (Kafka consumer)
```

## Prerequisites

- Docker & Docker Compose v2
- [k6](https://k6.io/docs/getting-started/installation/) (`brew install k6` on macOS)
- Make

## Quick Start

```bash
# Start monolith
make monolith-up

# Run baseline test
make test-baseline-monolith

# Switch to microservices
make down
make microservices-up

# Run same baseline test
make test-baseline-microservices
```

## Experiments

### Experiment 1 — Baseline

Compare normal latency and throughput (70% products, 20% users, 10% checkout).

```bash
make monolith-up
make test-baseline-monolith

make down && make microservices-up
make test-baseline-microservices
```

**Expected:** Monolith has slightly lower p50/p95 latency (no network hops).
Microservices add ~1-3ms per internal HTTP call.

---

### Experiment 2 — Payment CPU Hotspot

One heavy module degrades the whole monolith.

```bash
make monolith-up
make test-payment-cpu-monolith   # sets PAYMENT_MODE=cpu_heavy

make down && make microservices-up
make test-payment-cpu-microservices
```

**Expected:** In monolith, product/user endpoints slow down as payment CPU steals goroutine scheduling time.
In microservices, only checkout/payment slows — product and user stay fast.

---

### Experiment 3 — Payment Slow Dependency

Artificial payment delay shows goroutine/pool contention in the monolith.

```bash
# 300ms delay
DELAY_MS=300 make test-payment-delay-monolith
DELAY_MS=300 make test-payment-delay-microservices

# 1000ms delay
DELAY_MS=1000 make test-payment-delay-monolith
DELAY_MS=1000 make test-payment-delay-microservices
```

**Expected:** Monolith goroutines pile up waiting for payment, exhausting thread-like scheduling resources and slow-polluting the /products endpoint. Microservices isolate the delay.

---

### Experiment 4 — DB Connection Pool Contention

Small shared pool in monolith hurts unrelated endpoints.

```bash
POOL=5 make test-db-contention-monolith    # shared 5-connection pool
make test-db-contention-microservices      # each service gets its own pool
```

**Expected:** In the monolith, `GET /products` and `GET /users` wait for connections held by checkout/payment. In microservices, product-service and user-service have independent pools.

---

### Experiment 5 — Failure Isolation

```bash
# Payment returns 500
MODE=error make test-failure-monolith
MODE=error make test-failure-microservices

# Payment panics (kills monolith process!)
MODE=panic make test-failure-monolith
MODE=panic make test-failure-microservices
```

**Expected:** A payment panic kills the entire monolith. In microservices, only payment-service restarts; product-service and user-service stay healthy.

---

### Experiment 6 — Independent Scaling

```bash
# Scale whole monolith (all domains get 3 replicas)
REPLICAS=3 make test-scaling-monolith

# Scale only payment-service (targeted)
REPLICAS=3 make test-scaling-microservices

# Watch resource usage
make docker-stats
```

**Expected:** Monolith scales every module. Microservices can scale only the bottleneck. Check CPU × replicas cost per RPS.

---

### Experiment 7 — Operational Burden Scorecard

```bash
make scorecard
```

Outputs a table comparing:
- Number of Go modules, Dockerfiles, deployable units
- DB connection pool count
- Places to patch dependencies or upgrade Go version
- CI/CD pipeline count

---

## Observability

| URL | Purpose |
|-----|---------|
| http://localhost:9090 | Prometheus |
| http://localhost:3000 | Grafana (admin/admin) |
| http://localhost:6060/debug/pprof | pprof (monolith only) |
| http://localhost:8001 | Kong Admin API |

### Useful Prometheus queries

```promql
# Monolith Go goroutine count
go_goroutines{job="monolith"}

# Per-service HTTP request rate
rate(promhttp_metric_handler_requests_total[1m])

# DB connections in use (requires custom metric — see enhancement notes)
```

### pprof CPU profile (monolith)

```bash
go tool pprof http://localhost:6060/debug/pprof/profile?seconds=30
```

---

## Environment Variables Reference

| Variable | Default | Description |
|----------|---------|-------------|
| `PAYMENT_MODE` | `normal` | `normal` or `cpu_heavy` |
| `PAYMENT_DELAY_MS` | `0` | Artificial payment delay in milliseconds |
| `PAYMENT_FAILURE_MODE` | `none` | `none`, `error`, `panic`, `timeout` |
| `DB_MAX_OPEN_CONNS` | `25` (monolith), `10` (per service) | Max open DB connections |
| `DB_MAX_IDLE_CONNS` | `10` | Max idle DB connections |

---

## Project Structure

```
.
├── monolith/                    # Single Go service
│   ├── cmd/server/main.go
│   ├── internal/
│   │   ├── user/
│   │   ├── product/
│   │   ├── order/
│   │   ├── payment/             ← hotspot controls here
│   │   ├── notification/
│   │   ├── db/
│   │   ├── kafka/
│   │   └── middleware/
│   └── Dockerfile
├── microservices/               # 5 independent Go services
│   ├── user-service/
│   ├── product-service/
│   ├── order-service/           ← checkout orchestrator
│   ├── payment-service/         ← hotspot controls here
│   └── notification-service/
├── infra/
│   ├── postgres/migrations/
│   ├── kong/
│   ├── prometheus/
│   └── grafana/
├── k6/
│   ├── scripts/config.js
│   └── scenarios/               ← 6 experiment scripts
├── scripts/scorecard.sh
├── Makefile
├── docker-compose.monolith.yml
├── docker-compose.microservices.yml
├── RESULT_TEMPLATE.md
└── ANALYSIS_GUIDE.md
```
