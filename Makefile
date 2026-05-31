.PHONY: help network observability-up observability-down observability-reset down-all \
        monolith-up microservices-up microservices-grpc-up down migrate seed \
        test-invocation-monolith test-invocation-ms-http test-invocation-ms-grpc \
        test-baseline-monolith test-baseline-microservices \
        test-payment-cpu-monolith test-payment-cpu-microservices \
        test-payment-delay-monolith test-payment-delay-microservices \
        test-db-contention-monolith test-db-contention-microservices \
        test-failure-monolith test-failure-microservices \
        test-scaling-monolith test-scaling-microservices \
        test-tx-monolith-none test-tx-monolith-sqltx test-tx-microservices \
        scorecard logs-monolith logs-microservices

MONO_COMPOSE   = docker compose -f docker-compose.monolith.yml
MS_COMPOSE     = docker compose -f docker-compose.microservices.yml
OBS_COMPOSE    = docker compose -f docker-compose.observability.yml
K6             = k6 run

help:
	@echo ""
	@echo "Monolith vs Microservices — Available Commands"
	@echo "----------------------------------------------"
	@echo "  make network              Create shared Docker network (run once)"
	@echo "  make observability-up     Start Prometheus + Grafana (keep running)"
	@echo "  make observability-down   Stop observability stack"
	@echo ""
	@echo "  make monolith-up              Start monolith stack"
	@echo "  make microservices-up         Start microservices stack (HTTP mode)"
	@echo "  make microservices-grpc-up    Start microservices stack (gRPC mode)"
	@echo "  make down                Stop app stacks (observability keeps running)"
	@echo "  make migrate             Run DB migrations"
	@echo "  make seed                Seed test data"
	@echo ""
	@echo "  make test-invocation-monolith    # Exp 0: in-process function call latency"
	@echo "  make test-invocation-ms-http     # Exp 0: HTTP call latency"
	@echo "  make test-invocation-ms-grpc     # Exp 0: gRPC call latency"
	@echo "  make test-invocation-all         # Exp 0: run all three"
	@echo ""
	@echo "  make test-baseline-monolith"
	@echo "  make test-baseline-microservices"
	@echo "  make test-payment-cpu-monolith"
	@echo "  make test-payment-cpu-microservices"
	@echo "  make test-payment-delay-monolith       (DELAY_MS=300)"
	@echo "  make test-payment-delay-microservices  (DELAY_MS=300)"
	@echo "  make test-db-contention-monolith       (POOL=5)"
	@echo "  make test-db-contention-microservices"
	@echo "  make test-failure-monolith             (MODE=error)"
	@echo "  make test-failure-microservices        (MODE=error)"
	@echo "  make test-scaling-monolith"
	@echo "  make test-scaling-microservices"
	@echo "  make scorecard"
	@echo ""

# ─── Network & Observability ─────────────────────────────────────────────────

network:
	docker network create demo-net 2>/dev/null || true
	@echo "Network 'demo-net' ready"

observability-up: network
	$(OBS_COMPOSE) up -d
	@echo "Observability stack running (persists across app stack restarts)"
	@echo "  Prometheus : http://localhost:9090"
	@echo "  Grafana    : http://localhost:3000  (admin/admin)"

observability-down:
	$(OBS_COMPOSE) down

observability-reset:
	$(OBS_COMPOSE) down
	docker volume rm -f monolith_vs_microservices_prometheus_data monolith_vs_microservices_grafana_data
	$(OBS_COMPOSE) up -d
	@echo "Prometheus and Grafana data cleared and restarted."

# ─── Stack management ────────────────────────────────────────────────────────

monolith-up: network
	$(MONO_COMPOSE) up --build -d
	@echo "Monolith running at http://localhost:8080"
	@echo "pprof at http://localhost:6060/debug/pprof"

microservices-up: network
	$(MS_COMPOSE) up --build -d
	@echo "Microservices (HTTP mode) running"
	@echo "Kong API Gateway at http://localhost:8000"

microservices-grpc-up: network
	COMM_MODE=grpc $(MS_COMPOSE) up --build -d
	@echo "Microservices (gRPC mode) running — order-service calls user/product/payment via gRPC"
	@echo "Kong API Gateway at http://localhost:8000"
	@echo "Kong Admin at http://localhost:8001"

down:
	-$(MONO_COMPOSE) down -v
	-$(MS_COMPOSE) down -v
	@echo "App stacks stopped. Observability still running — use 'make observability-down' to stop it."

down-all:
	-$(MONO_COMPOSE) down -v
	-$(MS_COMPOSE) down -v
	-$(OBS_COMPOSE) down
	-docker volume rm -f monolith_vs_microservices_prometheus_data monolith_vs_microservices_grafana_data
	-docker network rm demo-net
	@echo "All stacks, volumes, and network removed."

migrate:
	@echo "Migrations run automatically via docker-entrypoint-initdb.d"

seed:
	@echo "Seed data is in 002_seed.sql — applied automatically on first start"

logs-monolith:
	$(MONO_COMPOSE) logs -f monolith

logs-microservices:
	$(MS_COMPOSE) logs -f order-service payment-service

# ─── Experiment 0: Cross-Domain Invocation Cost ──────────────────────────────
# Run all three to compare function-call vs HTTP vs gRPC overhead.

test-invocation-monolith:
	@echo "=== Invocation Cost: Monolith (in-process function calls) ==="
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/00_invocation_cost.js

test-invocation-ms-http:
	@echo "=== Invocation Cost: Microservices HTTP ==="
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/00_invocation_cost.js

test-invocation-ms-grpc:
	@echo "=== Invocation Cost: Microservices gRPC ==="
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/00_invocation_cost.js

# Run all three sequentially for easy comparison (requires both stacks to be up)
test-invocation-all: test-invocation-monolith test-invocation-ms-http test-invocation-ms-grpc

# ─── Experiment 1: Baseline ──────────────────────────────────────────────────

test-baseline-monolith:
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/01_baseline.js

test-baseline-microservices:
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/01_baseline.js

# ─── Experiment 2: CPU Hotspot ────────────────────────────────────────────────

test-payment-cpu-monolith:
	$(MONO_COMPOSE) stop monolith
	PAYMENT_MODE=cpu_heavy $(MONO_COMPOSE) up -d monolith
	@sleep 3
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/02_payment_cpu.js

test-payment-cpu-microservices:
	$(MS_COMPOSE) stop payment-service
	PAYMENT_MODE=cpu_heavy $(MS_COMPOSE) up -d payment-service
	@sleep 3
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/02_payment_cpu.js

# ─── Experiment 3: Payment Delay ─────────────────────────────────────────────

DELAY_MS ?= 300

test-payment-delay-monolith:
	$(MONO_COMPOSE) stop monolith
	PAYMENT_DELAY_MS=$(DELAY_MS) $(MONO_COMPOSE) up -d monolith
	@sleep 3
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/03_payment_delay.js

test-payment-delay-microservices:
	$(MS_COMPOSE) stop payment-service
	PAYMENT_DELAY_MS=$(DELAY_MS) $(MS_COMPOSE) up -d payment-service
	@sleep 3
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/03_payment_delay.js

# ─── Experiment 4: DB Contention ─────────────────────────────────────────────

POOL ?= 5

test-db-contention-monolith:
	$(MONO_COMPOSE) stop monolith
	DB_MAX_OPEN_CONNS=$(POOL) $(MONO_COMPOSE) up -d monolith
	@sleep 3
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/04_db_contention.js

test-db-contention-microservices:
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/04_db_contention.js

# ─── Experiment 5: Failure Isolation ─────────────────────────────────────────

MODE ?= error

test-failure-monolith:
	$(MONO_COMPOSE) stop monolith
	PAYMENT_FAILURE_MODE=$(MODE) $(MONO_COMPOSE) up -d monolith
	@sleep 3
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/05_failure_isolation.js

test-failure-microservices:
	$(MS_COMPOSE) stop payment-service
	PAYMENT_FAILURE_MODE=$(MODE) $(MS_COMPOSE) up -d payment-service
	@sleep 3
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/05_failure_isolation.js

# ─── Experiment 6: Scaling ───────────────────────────────────────────────────

REPLICAS ?= 3

test-scaling-monolith:
	$(MONO_COMPOSE) up -d --scale monolith=$(REPLICAS)
	@sleep 5
	BASE_URL=http://localhost:8080 $(K6) k6/scenarios/06_scaling.js

test-scaling-microservices:
	$(MS_COMPOSE) up -d --scale payment-service=$(REPLICAS)
	@sleep 5
	BASE_URL=http://localhost:8000 $(K6) k6/scenarios/06_scaling.js

# ─── Experiment 7: Transaction Atomicity ─────────────────────────────────────
# Run with PAYMENT_FAILURE_MODE=error to observe data consistency behaviour.

test-tx-monolith-none:
	@echo "=== Experiment 7: Monolith TRANSACTION_MODE=none (expect orphaned rows) ==="
	TRANSACTION_MODE=none PAYMENT_FAILURE_MODE=error $(MONO_COMPOSE) up -d --build
	sleep 5
	$(K6) k6/scenarios/07_transaction_atomicity.js -e TARGET_URL=http://localhost:8080

test-tx-monolith-sqltx:
	@echo "=== Experiment 7: Monolith TRANSACTION_MODE=sql_tx (expect zero orphaned rows) ==="
	TRANSACTION_MODE=sql_tx PAYMENT_FAILURE_MODE=error $(MONO_COMPOSE) up -d --build
	sleep 5
	$(K6) k6/scenarios/07_transaction_atomicity.js -e TARGET_URL=http://localhost:8080

test-tx-microservices:
	@echo "=== Experiment 7: Microservices Saga (expect cancelled orders, compensated saga_log) ==="
	PAYMENT_FAILURE_MODE=error $(MS_COMPOSE) up -d --build
	sleep 10
	$(K6) k6/scenarios/07_transaction_atomicity.js -e TARGET_URL=http://localhost:8000

# ─── Scorecard ───────────────────────────────────────────────────────────────

scorecard:
	@bash scripts/scorecard.sh

# ─── Helpers ─────────────────────────────────────────────────────────────────

docker-stats:
	docker stats --no-stream

reset-payment-mode-monolith:
	$(MONO_COMPOSE) stop monolith
	$(MONO_COMPOSE) up -d monolith

reset-payment-mode-microservices:
	$(MS_COMPOSE) stop payment-service
	$(MS_COMPOSE) up -d payment-service
