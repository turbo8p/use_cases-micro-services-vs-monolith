/**
 * Experiment 0: Cross-Domain Invocation Cost
 *
 * Purpose: Quantify the overhead of each communication boundary.
 *
 * Run 3 times and compare checkout latency:
 *
 *   1. Monolith (in-process function calls):
 *      BASE_URL=http://localhost:8080
 *      → user.Exists()        ~nanoseconds
 *      → product.GetProduct() ~nanoseconds
 *      → payment.Process()    ~nanoseconds
 *
 *   2. Microservices HTTP (TCP + HTTP/1.1 + JSON per hop):
 *      BASE_URL=http://localhost:8000  (COMM_MODE=http)
 *      → HTTP GET /users/exists/:id   ~0.5-3ms
 *      → HTTP GET /products/:id       ~0.5-3ms
 *      → HTTP POST /payments/process  ~0.5-3ms
 *      Total overhead: ~1.5-9ms extra vs monolith
 *
 *   3. Microservices gRPC (TCP + HTTP/2 + JSON, persistent conn):
 *      BASE_URL=http://localhost:8000  (COMM_MODE=grpc)
 *      → gRPC Exists          ~0.3-1.5ms
 *      → gRPC GetProduct      ~0.3-1.5ms
 *      → gRPC ProcessPayment  ~0.3-1.5ms
 *      Total overhead: ~0.9-4.5ms extra vs monolith
 *
 * What you'll observe:
 *   - Function call overhead:     ~0µs    (no serialization, no network)
 *   - HTTP call overhead/hop:     ~1-5ms  (connection reuse helps, but framing + JSON + syscall)
 *   - gRPC call overhead/hop:     ~0.5-2ms (HTTP/2 mux, persistent conn, smaller frame overhead)
 *   - Serialization per HTTP hop: ~50-200µs of JSON marshal/unmarshal
 *   - Retry/timeout tracking:     constant overhead per call added by client logic
 *
 * Usage:
 *   # Monolith (in-process)
 *   make monolith-up
 *   BASE_URL=http://localhost:8080 k6 run k6/scenarios/00_invocation_cost.js
 *
 *   # Microservices HTTP
 *   make microservices-up
 *   BASE_URL=http://localhost:8000 k6 run k6/scenarios/00_invocation_cost.js
 *
 *   # Microservices gRPC
 *   COMM_MODE=grpc make microservices-up
 *   BASE_URL=http://localhost:8000 k6 run k6/scenarios/00_invocation_cost.js
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend, Counter } from "k6/metrics";
import { USERS, PRODUCTS, randomItem } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  scenarios: {
    // Constant low concurrency to isolate per-call overhead, not contention
    invocation_cost: {
      executor: "constant-vus",
      vus: 10,
      duration: "90s",
    },
  },
  thresholds: {
    // We're measuring, not enforcing — set generous thresholds
    http_req_failed: ["rate<0.01"],
  },
};

// Custom metrics — record checkout latency separately for each transport
const checkoutTotal      = new Trend("checkout_total_ms",      true);
const checkoutP50Marker  = new Counter("checkout_under_5ms");
const checkoutP95Marker  = new Counter("checkout_under_20ms");

export default function () {
  const payload = JSON.stringify({
    user_id:    randomItem(USERS),
    product_id: randomItem(PRODUCTS),
    quantity:   1,
  });

  const res = http.post(`${baseURL}/checkout`, payload, {
    headers: { "Content-Type": "application/json" },
    timeout: "30s",
    tags:    { name: "checkout" },
  });

  checkoutTotal.add(res.timings.duration);

  if (res.timings.duration < 5)  checkoutP50Marker.add(1);
  if (res.timings.duration < 20) checkoutP95Marker.add(1);

  check(res, {
    "checkout 201": (r) => r.status === 201,
    "has order_id": (r) => {
      try { return JSON.parse(r.body).order_id !== undefined; }
      catch { return false; }
    },
  });

  // Minimal sleep — we want to measure per-call cost, not throughput
  sleep(0.05);
}

export function handleSummary(data) {
  const d = data.metrics.checkout_total_ms;
  if (!d) return {};

  console.log("\n=== Invocation Cost Summary ===");
  console.log(`Target:  ${baseURL}`);
  console.log(`Calls:   ${d.values.count}`);
  console.log(`p50:     ${d.values["p(50)"].toFixed(2)} ms`);
  console.log(`p75:     ${d.values["p(75)"].toFixed(2)} ms`);
  console.log(`p95:     ${d.values["p(95)"].toFixed(2)} ms`);
  console.log(`p99:     ${d.values["p(99)"].toFixed(2)} ms`);
  console.log(`avg:     ${d.values.avg.toFixed(2)} ms`);
  console.log(`min:     ${d.values.min.toFixed(2)} ms`);
  console.log(`max:     ${d.values.max.toFixed(2)} ms`);
  console.log("================================\n");
  console.log("Compare these numbers across 3 runs:");
  console.log("  Run 1: Monolith         → BASE_URL=http://localhost:8080");
  console.log("  Run 2: MS HTTP   mode   → BASE_URL=http://localhost:8000 COMM_MODE=http");
  console.log("  Run 3: MS gRPC   mode   → BASE_URL=http://localhost:8000 COMM_MODE=grpc");

  return {};
}
