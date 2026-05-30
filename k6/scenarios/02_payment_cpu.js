/**
 * Experiment 2: Payment CPU Hotspot
 *
 * Before running, set PAYMENT_MODE=cpu_heavy in the target environment.
 *
 * Usage:
 *   PAYMENT_MODE=cpu_heavy make monolith-up
 *   BASE_URL=http://localhost:8080 k6 run k6/scenarios/02_payment_cpu.js
 *
 * Watch: do product/user endpoints slow down in the monolith?
 *        Are they isolated in microservices?
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend } from "k6/metrics";
import { USERS, PRODUCTS, randomItem, thresholds } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  stages: [
    { duration: "20s", target: 30 },
    { duration: "90s", target: 80 },
    { duration: "20s", target: 0  },
  ],
  thresholds,
};

const checkoutDuration = new Trend("checkout_duration", true);
const productDuration   = new Trend("product_duration",  true);
const userDuration      = new Trend("user_duration",     true);

export default function () {
  const rand = Math.random();

  if (rand < 0.50) {
    const res = http.get(`${baseURL}/products`);
    productDuration.add(res.timings.duration);
    check(res, { "products 200": (r) => r.status === 200 });

  } else if (rand < 0.75) {
    const res = http.get(`${baseURL}/users/${randomItem(USERS)}`);
    userDuration.add(res.timings.duration);
    check(res, { "user 200": (r) => r.status === 200 });

  } else {
    // Heavy checkout (40% of traffic hits the CPU hotspot)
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

  sleep(0.05);
}
