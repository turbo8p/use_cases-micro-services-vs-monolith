// Experiment 7 — Transaction Atomicity
//
// Demonstrates the data-consistency gap between:
//   Monolith TRANSACTION_MODE=none  → orphaned 'pending' orders after payment failure
//   Monolith TRANSACTION_MODE=sql_tx → zero orphaned rows (automatic DB rollback)
//   Microservices (orchestrated saga) → 'cancelled' orders + saga_log shows 'compensated'
//
// Run PAYMENT_FAILURE_MODE=error so every payment attempt fails, then inspect
// the DB to count orphaned vs compensated rows.
//
// Usage:
//   # Monolith without tx (produces orphaned rows):
//   TRANSACTION_MODE=none PAYMENT_FAILURE_MODE=error make monolith-up
//   k6 run k6/scenarios/07_transaction_atomicity.js -e TARGET_URL=http://localhost:8080
//
//   # Monolith with tx (zero orphaned rows):
//   TRANSACTION_MODE=sql_tx PAYMENT_FAILURE_MODE=error make monolith-up
//   k6 run k6/scenarios/07_transaction_atomicity.js -e TARGET_URL=http://localhost:8080
//
//   # Microservices saga (cancelled orders, compensated saga_log):
//   PAYMENT_FAILURE_MODE=error make microservices-up
//   k6 run k6/scenarios/07_transaction_atomicity.js -e TARGET_URL=http://localhost:8000

import http from 'k6/http';
import { check, sleep } from 'k6';
import { Trend, Rate, Counter } from 'k6/metrics';

const checkoutDuration = new Trend('checkout_duration', true);
const errorRate        = new Rate('error_rate');
const failedCheckouts  = new Counter('failed_checkouts');
const successCheckouts = new Counter('successful_checkouts');

export const options = {
  vus:      30,
  duration: '60s',
  thresholds: {
    // All requests should fail (PAYMENT_FAILURE_MODE=error)
    // — non-zero success rate would mean the env var isn't set.
    'error_rate': ['rate>0.9'],
  },
};

const TARGET_URL = __ENV.TARGET_URL || 'http://localhost:8080';

// Fixed user/product UUIDs from 002_seed.sql
const USERS = [
  'a0eebc99-9c0b-4ef8-bb6d-6bb9bd380a11',
  'b1eebc99-9c0b-4ef8-bb6d-6bb9bd380a12',
  'c2eebc99-9c0b-4ef8-bb6d-6bb9bd380a13',
];
const PRODUCTS = [
  'd3eebc99-9c0b-4ef8-bb6d-6bb9bd380a14',
  'e4eebc99-9c0b-4ef8-bb6d-6bb9bd380a15',
  'f5eebc99-9c0b-4ef8-bb6d-6bb9bd380a16',
];

export default function () {
  const user    = USERS[Math.floor(Math.random() * USERS.length)];
  const product = PRODUCTS[Math.floor(Math.random() * PRODUCTS.length)];

  const res = http.post(
    `${TARGET_URL}/checkout`,
    JSON.stringify({ user_id: user, product_id: product, quantity: 1 }),
    { headers: { 'Content-Type': 'application/json' }, timeout: '10s' },
  );

  checkoutDuration.add(res.timings.duration);

  const ok = check(res, {
    'checkout responded': (r) => r.status !== 0,
  });

  if (res.status >= 200 && res.status < 300) {
    successCheckouts.add(1);
    errorRate.add(false);
  } else {
    failedCheckouts.add(1);
    errorRate.add(true);
  }

  sleep(0.1);
}

export function handleSummary(data) {
  const failed    = data.metrics.failed_checkouts?.values?.count  ?? 0;
  const succeeded = data.metrics.successful_checkouts?.values?.count ?? 0;
  const p50       = data.metrics.checkout_duration?.values?.['p(50)'] ?? 0;
  const p95       = data.metrics.checkout_duration?.values?.['p(95)'] ?? 0;

  const report = `
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
  Experiment 7 — Transaction Atomicity Results
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

  Total requests   : ${failed + succeeded}
  Failed (expected): ${failed}
  Succeeded        : ${succeeded}  ← should be ~0 with PAYMENT_FAILURE_MODE=error

  Checkout p50: ${p50.toFixed(1)} ms
  Checkout p95: ${p95.toFixed(1)} ms

━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
  DB Consistency Check (run these manually after the test)
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

  -- Orphaned orders (monolith TRANSACTION_MODE=none → expect 'pending' rows)
  -- Zero 'pending' rows (monolith TRANSACTION_MODE=sql_tx → all rolled back)
  -- 'cancelled' orders + 'compensated' saga_log (microservices saga)

  SELECT status, COUNT(*) FROM orders GROUP BY status ORDER BY status;

  -- Microservices only: saga state breakdown
  SELECT status, COUNT(*) FROM saga_log GROUP BY status ORDER BY status;

  -- Ghost payment check (payment-service committed but order never marked paid)
  SELECT sl.saga_id, sl.status, sl.payment_id, sl.error_msg
  FROM   saga_log sl
  WHERE  sl.status IN ('compensated','failed')
    AND  sl.payment_id IS NOT NULL
  LIMIT  10;

━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
  Expected Results
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━

  Monolith TRANSACTION_MODE=none:
    orders: pending=${failed} (orphaned), failed=<some>
    saga_log: (not applicable)

  Monolith TRANSACTION_MODE=sql_tx:
    orders: pending=0, failed=0  (all rolled back atomically)
    saga_log: (not applicable)

  Microservices (orchestrated saga):
    orders: cancelled=${failed} (compensated), pending=0
    saga_log: compensated=${failed}
━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━
`;

  console.log(report);
  return { stdout: report };
}
