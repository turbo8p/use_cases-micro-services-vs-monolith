# Experiment Results

Date: ___________
Machine: ___________  (CPU cores: ___, RAM: ___)
Docker resources: CPU=___, Memory=___

---

## Experiment 1 — Baseline

### Monolith (DB_MAX_OPEN_CONNS=25)

| Metric | Value |
|--------|-------|
| RPS | |
| p50 latency | |
| p95 latency | |
| p99 latency | |
| Error rate | |
| CPU usage (avg) | |
| Memory usage | |
| Go goroutines | |

### Microservices

| Metric | Value |
|--------|-------|
| RPS | |
| p50 latency | |
| p95 latency | |
| p99 latency | |
| Error rate | |
| CPU usage total | |
| Memory total | |

### Observations

> _Write your observations here. Did monolith have lower latency? Did microservices show extra latency from Kong + internal HTTP hops?_

---

## Experiment 2 — Payment CPU Hotspot (PAYMENT_MODE=cpu_heavy)

### Monolith

| Endpoint | p50 (normal) | p50 (cpu_heavy) | Change |
|----------|-------------|-----------------|--------|
| GET /products | | | |
| GET /users/:id | | | |
| POST /checkout | | | |

### Microservices

| Endpoint | p50 (normal) | p50 (cpu_heavy) | Change |
|----------|-------------|-----------------|--------|
| GET /products | | | |
| GET /users/:id | | | |
| POST /checkout | | | |

### Observations

> _Did product/user endpoints slow down in the monolith? Were they isolated in microservices?_

---

## Experiment 3 — Payment Slow Dependency

| Delay | Monolith /products p95 | Monolith /checkout p95 | MS /products p95 | MS /checkout p95 |
|-------|----------------------|----------------------|-----------------|-----------------|
| 0ms   | | | | |
| 300ms | | | | |
| 1000ms | | | | |

### Observations

> _At what delay did the monolith's product endpoint start degrading?_

---

## Experiment 4 — DB Connection Pool Contention

| Config | /products p95 | /users p95 | /checkout p95 | Errors |
|--------|--------------|-----------|--------------|--------|
| Monolith POOL=25 | | | | |
| Monolith POOL=5 | | | | |
| Microservices | | | | |

### Observations

> _How quickly did unrelated endpoints suffer in the monolith with a small pool?_

---

## Experiment 5 — Failure Isolation

### failure_mode=error

| Metric | Monolith | Microservices |
|--------|----------|---------------|
| /products still serving | yes/no | yes/no |
| /users still serving | yes/no | yes/no |
| Checkout error rate | | |
| Service recovery time | | |

### failure_mode=panic

| Metric | Monolith | Microservices |
|--------|----------|---------------|
| Whole system down | yes/no | yes/no |
| Only payment down | yes/no | yes/no |
| Auto-restart time | | |

### Observations

---

## Experiment 6 — Independent Scaling

### Monolith (3 replicas)

| Metric | 1 replica | 3 replicas | Ratio |
|--------|-----------|-----------|-------|
| RPS | | | |
| CPU total | | | |
| Memory total | | | |
| Cost per RPS | | | |

### Microservices (3 payment-service replicas only)

| Metric | 1 replica | 3 replicas | Ratio |
|--------|-----------|-----------|-------|
| RPS | | | |
| CPU total | | | |
| Memory total | | | |
| Cost per RPS | | | |

### Observations

---

## Experiment 7 — Operational Burden Scorecard

Paste output of `make scorecard` here:

```
(paste here)
```

### Manual measurements

| Activity | Monolith time | Microservices time |
|----------|--------------|-------------------|
| `docker compose up` (cold) | | |
| Deploy a 1-line change to payment logic | | |
| Find logs for a single order_id | | |
| Patch a CVE in a library | | |
| Upgrade Go version | | |

---

## Summary & Conclusions

| Question | Answer |
|----------|--------|
| Which is faster at low traffic? | |
| Which handles payment failure better? | |
| Which scales more efficiently? | |
| Which is easier to operate? | |
| When would you choose microservices? | |
