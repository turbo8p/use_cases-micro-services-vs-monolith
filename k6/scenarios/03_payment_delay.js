/**
 * Experiment 3: Payment Slow Dependency
 *
 * Before running, set PAYMENT_DELAY_MS to 300 or 1000.
 *
 * Usage:
 *   PAYMENT_DELAY_MS=300 make monolith-up
 *   BASE_URL=http://localhost:8080 k6 run k6/scenarios/03_payment_delay.js
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend } from "k6/metrics";
import { USERS, PRODUCTS, randomItem } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  stages: [
    { duration: "20s", target: 40 },
    { duration: "2m",  target: 100 },
    { duration: "20s", target: 0   },
  ],
  thresholds: {
    http_req_failed: ["rate<0.10"],
  },
};

const checkoutDuration = new Trend("checkout_duration", true);
const productDuration   = new Trend("product_duration",  true);

export default function () {
  // Mix of fast and slow requests
  if (Math.random() < 0.6) {
    const res = http.get(`${baseURL}/products`);
    productDuration.add(res.timings.duration);
    check(res, { "products 200": (r) => r.status === 200 });
  } else {
    const payload = JSON.stringify({
      user_id:    randomItem(USERS),
      product_id: randomItem(PRODUCTS),
      quantity:   1,
    });
    const res = http.post(`${baseURL}/checkout`, payload, {
      headers: { "Content-Type": "application/json" },
      timeout: "35s",
    });
    checkoutDuration.add(res.timings.duration);
    check(res, { "checkout ok": (r) => r.status === 201 });
  }

  sleep(0.05);
}
