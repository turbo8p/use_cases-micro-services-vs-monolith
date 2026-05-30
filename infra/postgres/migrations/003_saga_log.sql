-- saga_log persists orchestrator state for the Orchestration-based Saga pattern.
-- Each row represents one checkout attempt in the microservices architecture.
-- The orchestrator UPSERTs on saga_id to keep the latest status visible.
--
-- Status transitions:
--   started → order_created → payment_done → completed
--                  ↓                ↓
--            compensating ←── compensating
--                  ↓
--           compensated | failed
CREATE TABLE IF NOT EXISTS saga_log (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    saga_id     UUID NOT NULL,
    status      TEXT NOT NULL,
    order_id    TEXT,
    user_id     TEXT,
    amount      NUMERIC(12, 2),
    payment_id  TEXT,
    error_msg   TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT saga_log_saga_id_unique UNIQUE (saga_id)
);

CREATE INDEX IF NOT EXISTS saga_log_status_idx ON saga_log (status);
CREATE INDEX IF NOT EXISTS saga_log_order_id_idx ON saga_log (order_id);
