/**
 * Experiment 1: Baseline
 * 70% GET /products  20% GET /users/:id  10% POST /checkout
 *
 * Usage:
 *   BASE_URL=http://localhost:8080 k6 run k6/scenarios/01_baseline.js
 *   BASE_URL=http://localhost:8000 k6 run k6/scenarios/01_baseline.js  (microservices via Kong)
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend, Rate, Counter } from "k6/metrics";
import { USERS, PRODUCTS, randomItem, thresholds } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  stages: [
    { duration: "30s", target: 20 },
    { duration: "2m",  target: 50 },
    { duration: "30s", target: 0  },
  ],
  thresholds,
};

const checkoutDuration = new Trend("checkout_duration", true);
const productDuration   = new Trend("product_duration",  true);
const userDuration      = new Trend("user_duration",     true);
const checkoutErrors    = new Rate("checkout_errors");

export default function () {
  const rand = Math.random();

  if (rand < 0.70) {
    // GET /products (70%)
    const res = http.get(`${baseURL}/products`);
    productDuration.add(res.timings.duration);
    check(res, { "products 200": (r) => r.status === 200 });

  } else if (rand < 0.90) {
    // GET /users/:id (20%)
    const res = http.get(`${baseURL}/users/${randomItem(USERS)}`);
    userDuration.add(res.timings.duration);
    check(res, { "user 200": (r) => r.status === 200 });

  } else {
    // POST /checkout (10%)
    const payload = JSON.stringify({
      user_id:    randomItem(USERS),
      product_id: randomItem(PRODUCTS),
      quantity:   1,
    });
    const res = http.post(`${baseURL}/checkout`, payload, {
      headers: { "Content-Type": "application/json" },
    });
    checkoutDuration.add(res.timings.duration);
    const ok = check(res, { "checkout 201": (r) => r.status === 201 });
    checkoutErrors.add(!ok);
  }

  sleep(0.1);
}
