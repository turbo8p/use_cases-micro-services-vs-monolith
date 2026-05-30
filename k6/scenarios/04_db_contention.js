/**
 * Experiment 4: DB Connection Pool Contention
 *
 * Run monolith with a small shared pool: DB_MAX_OPEN_CONNS=5
 * Run microservices with per-service pools (each service defaults to 10).
 *
 * Usage:
 *   DB_MAX_OPEN_CONNS=5 make monolith-up
 *   BASE_URL=http://localhost:8080 k6 run k6/scenarios/04_db_contention.js
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend } from "k6/metrics";
import { USERS, PRODUCTS, randomItem } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  stages: [
    { duration: "20s", target: 50 },
    { duration: "2m",  target: 150 },
    { duration: "20s", target: 0   },
  ],
  thresholds: {
    http_req_failed: ["rate<0.15"],
    "product_duration": ["p(95)<500"],
    "user_duration": ["p(95)<500"],
  },
};

const productDuration = new Trend("product_duration", true);
const userDuration    = new Trend("user_duration",    true);
const checkoutDuration = new Trend("checkout_duration", true);

export default function () {
  const rand = Math.random();

  if (rand < 0.40) {
    const res = http.get(`${baseURL}/products`);
    productDuration.add(res.timings.duration);
    check(res, { "products ok": (r) => r.status === 200 });

  } else if (rand < 0.70) {
    const res = http.get(`${baseURL}/users/${randomItem(USERS)}`);
    userDuration.add(res.timings.duration);
    check(res, { "user ok": (r) => r.status === 200 });

  } else {
    // Heavy checkout hammers the DB pool
    const payload = JSON.stringify({
      user_id:    randomItem(USERS),
      product_id: randomItem(PRODUCTS),
      quantity:   1,
    });
    const res = http.post(`${baseURL}/checkout`, payload, {
      headers: { "Content-Type": "application/json" },
      timeout: "30s",
    });
    checkoutDuration.add(res.timings.duration);
    check(res, { "checkout ok": (r) => r.status === 201 });
  }

  sleep(0.02);
}
