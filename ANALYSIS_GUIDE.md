# Analysis Guide — How to Interpret Results

## How to read k6 output

```
http_req_duration......: avg=12ms  min=2ms  med=8ms  max=800ms  p(90)=30ms  p(95)=45ms
http_req_failed........: 0.50%  ✗ 250 ✓ 49750
```

- **p50 (med)**: Half your requests were faster than this. Good for "typical" experience.
- **p95**: 95% of requests were faster. Use this to evaluate SLA compliance.
- **p99**: Worst-case tail. Important for detecting resource contention.
- **Error rate**: Anything above 1% in production is usually alarming.

---

## Experiment 1 — Baseline: What to look for

**Monolith advantage:**
- Lower p50 and p95 for all endpoints (no internal network hop, no serialization overhead)
- Expect monolith to be ~1-5ms faster per call under normal conditions

**Microservices overhead to measure:**
- Kong routing: ~0.5-1ms
- Each internal HTTP call: ~1-3ms per hop
- `/checkout` has 3 internal hops (user + product + payment): expect +5-10ms vs monolith

**Conclusion signal:** If microservices p95 ≤ monolith p95 + 10ms, the overhead is acceptable and network is not a bottleneck.

---

## Experiment 2 — CPU Hotspot: What to look for

**The key question:** Does CPU used by payment work "steal" from other handlers?

**In the monolith:**
- Go's scheduler is cooperative within a single process
- CPU-heavy payment goroutines will eventually yield, but under load they create scheduling pressure
- Watch `go_goroutines` metric: if it climbs steadily, goroutines are backing up
- Watch p99 for `/products` — if it grows significantly during payment load, you have resource interference

**In microservices:**
- Payment CPU is isolated to the payment-service container
- product-service and user-service should show flat latency regardless of payment load
- Compare `product_duration` p95 before and during cpu_heavy mode in both architectures

**Smoking gun:** Monolith p99(/products) grows >2x during cpu_heavy. Microservices p99(/products) stays flat.

---

## Experiment 3 — Slow Dependency: What to look for

**Goroutine buildup in the monolith:**
- With PAYMENT_DELAY_MS=300 and 100 concurrent users, 30% hitting checkout:
  - 30 goroutines are blocked waiting for payment at any moment
  - Those goroutines still hold memory (~8KB each for stack + any allocated context)
  - Under sustained load, goroutine count climbs → GC pressure → increased latency across all endpoints

**DB pool exhaustion cascade:**
- Goroutines waiting for payment also hold DB transactions if they started one
- Other endpoints wait for DB connections → their latency rises

**What to plot in Grafana:**
1. `go_goroutines` over time (monolith)
2. p95 of `/products` and p95 of `/checkout` on the same timeline
3. Look for correlation: when checkout p95 spikes, does /products p95 follow?

**Microservices:**
- Slow payment causes checkout goroutines in order-service to pile up
- But these are container-isolated — product-service goroutine count is unaffected
- product-service p95 should remain flat

---

## Experiment 4 — DB Pool Contention: What to look for

**Theory:**
- Monolith has 1 pool shared by all modules. If checkout/payment holds connections longer, user/product queries queue.
- Each microservice has its own pool. user-service has `USER_DB_MAX_OPEN_CONNS=10` independent connections.

**How to confirm:**
1. Run POOL=5 on monolith with high checkout traffic
2. Watch p99 of `/users/:id` — should spike even though user queries are fast
3. Microservices: run same load, user-service p99 stays low

**Measurement tip:**
- Add `pg_stat_activity` query to check waiting connections:
  ```sql
  SELECT count(*), wait_event_type, wait_event
  FROM pg_stat_activity
  WHERE state = 'active'
  GROUP BY 2, 3;
  ```

---

## Experiment 5 — Failure Isolation: What to look for

### mode=error
- Both architectures: checkout returns errors
- Monolith: user/product still serve OK (no panic)
- Microservices: user/product still serve OK
- **Difference is minimal** with errors — both handle it gracefully

### mode=panic
- **Monolith**: The entire Go process exits. Docker restarts it. During restart (~5-10s), ALL endpoints are down (products, users, checkout).
- **Microservices**: Only payment-service container crashes. Docker restarts just that one. Product and user endpoints serve normally throughout.

**The blast radius difference is most visible here.**

### mode=timeout
- Monolith: goroutines pile up waiting 60s each. Context timeouts fire. All connection pool connections eventually occupied.
- Microservices: order-service times out calling payment, returns 503 to clients. Product/user unaffected.

---

## Experiment 6 — Scaling: What to look for

**Monolith scaling:**
- Adding replicas scales ALL domains together (user + product + order + payment + notification)
- CPU × 3, Memory × 3 for 3 replicas
- If only payment is the bottleneck, you're wasting resources scaling everything else

**Microservices scaling:**
- Scale only payment-service × 3
- Product and user service resources unchanged
- Total cost increase = only payment-service overhead × 2 extra replicas

**Cost efficiency metric:**
```
Cost per RPS = (CPU% × $/CPU + Memory_MB × $/GB) / RPS
```

Compare this before and after scaling. Microservices should have better cost/RPS when only one service is the bottleneck.

**Note:** At low traffic, microservices idle overhead (5 processes always running) makes them more expensive than a single monolith process.

---

## Experiment 7 — Operational Burden: What to look for

There's no "performance number" here — the value is in the multiplication factor.

| Dimension | Monolith | Microservices (5 services) |
|-----------|----------|---------------------------|
| Patch one vulnerable library | Edit 1 go.mod | Edit 5 go.mod files, rebuild 5 images |
| Upgrade Go 1.22 → 1.23 | Edit 1 Dockerfile | Edit 5 Dockerfiles |
| Debug one failed order | 1 log stream | Correlate logs from 5 services using trace/order ID |
| Deploy a 1-line fix | Restart 1 container | Build + restart the affected service only (advantage!) |
| Local development | `docker compose up` = 1 service | `docker compose up` = 5 services + Kong + Kafka |
| Monitor service health | 1 health check | 5 health checks |

**Key insight:** Microservices shift *runtime* complexity (shared resources, blast radius) into *operational* complexity (more moving parts). It's a real trade-off, not a free lunch.

---

## Balanced Conclusion Framework

Ask yourself these questions before choosing an architecture:

1. **Team size:** Can independent teams own and deploy services autonomously? (Microservices benefit)
2. **Traffic patterns:** Does one domain get 100× more load than others? (Microservices benefit)
3. **Fault tolerance requirement:** Can the business tolerate full outages from a single module failure? (Microservices benefit)
4. **Operational maturity:** Do you have CI/CD, observability, and on-call processes for N services? (Monolith benefit if not)
5. **Development speed:** Are you building something new where requirements change fast? (Monolith benefit — easier to refactor across modules)

**Rule of thumb:** Start as a modular monolith. Extract services only when a specific module has clear scaling, fault isolation, or team autonomy needs — and only when you have the operational infrastructure to support it.

---

## Experiment 7 — Transaction Atomicity

**Question:** When a payment fails mid-checkout, how does each architecture protect data consistency?

### Setup

```bash
# Monolith without transactions (baseline — data inconsistency visible)
TRANSACTION_MODE=none PAYMENT_FAILURE_MODE=error make test-tx-monolith-none

# Monolith with SQL transaction (ACID rollback)
TRANSACTION_MODE=sql_tx PAYMENT_FAILURE_MODE=error make test-tx-monolith-sqltx

# Microservices orchestrated saga (compensation, not rollback)
PAYMENT_FAILURE_MODE=error make test-tx-microservices
```

After each run, inspect the DB:

```sql
-- Order status distribution
SELECT status, COUNT(*) FROM orders GROUP BY status ORDER BY status;

-- Microservices: saga state breakdown
SELECT status, COUNT(*) FROM saga_log GROUP BY status ORDER BY status;

-- Ghost payment check
SELECT saga_id, status, payment_id, error_msg FROM saga_log
WHERE status IN ('compensated','failed') AND payment_id IS NOT NULL LIMIT 10;
```

### Transaction Complexity Scorecard

| Dimension | Monolith (`sql_tx`) | Microservices (Orchestrated Saga) |
|-----------|---------------------|-----------------------------------|
| Lines of code | ~15 | ~150 |
| Atomicity guarantee | ACID (full rollback) | None — eventual consistency only |
| Failure handling | Automatic `Rollback()` | Explicit state machine + compensations |
| Saga state persistence needed? | No | Yes (`saga_log` table) |
| Compensation can itself fail? | N/A | Yes — double failure = partial state |
| Partial state visible to readers? | Never (invisible to all readers) | Yes — during saga transitions |
| Ghost payment possible? | No | Yes (payment committed before mark-paid fails) |
| Crash recovery | Automatic (DB rolls back on disconnect) | Manual (query `saga_log`, replay or alert) |
| Developer model | `BEGIN/COMMIT` block | Design state machine + each compensation |
| Extra infrastructure | None | `saga_log` table, status enum, orchestrator |

### Expected Results

**Monolith `TRANSACTION_MODE=none`:**
- `orders` table: mix of `pending` and `failed` rows — the `pending` ones are orphaned (order created, payment never succeeded, no clean rollback)
- Root cause: three independent `ExecContext` calls; if the second fails, the first is already committed

**Monolith `TRANSACTION_MODE=sql_tx`:**
- `orders` table: zero `pending` rows — every failed payment triggers an automatic `ROLLBACK` that undoes the order `INSERT`
- The DB engine provides the guarantee; no application-level compensation code needed

**Microservices (Orchestrated Saga):**
- `orders` table: `cancelled` rows (compensation ran successfully) — not `pending` or `failed`
- `saga_log` table: `compensated` status — the orchestrator recorded every state transition
- Ghost payment column: `null` (payment-service returned error before its INSERT in this experiment)
- Key limitation: if payment-service committed its row *before* returning an error, the ghost payment column would be non-null and no compensation is possible — this is the fundamental ACID gap

### Key Insight

The monolith can share a single `*sql.DB` pool across all domain services because they run in the same process. A `*sql.Tx` spans `order.Repository.Create` AND `payment.Service.ProcessPayment` within one `BEGIN...COMMIT`. This is physically impossible in microservices — each service has its own connection pool to its own database.

The Saga pattern closes the *observable* consistency gap (no stuck `pending` rows) but does not close the *atomicity* gap. Compensations are new forward writes, not invisible rollbacks. During the window between steps, other readers can observe intermediate state.
