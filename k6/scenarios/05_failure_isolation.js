/**
 * Experiment 5: Failure Isolation
 *
 * Set PAYMENT_FAILURE_MODE=error|panic|timeout
 *
 * Monitor: do product/user endpoints stay healthy?
 * Monolith with panic: whole process dies.
 * Microservices with panic: only payment-service restarts.
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend, Rate } from "k6/metrics";
import { USERS, PRODUCTS, randomItem } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  stages: [
    { duration: "10s", target: 20 },
    { duration: "2m",  target: 40 },
    { duration: "10s", target: 0  },
  ],
  thresholds: {
    // Products and users should stay fast even when payment fails
    "product_duration": ["p(95)<300"],
    "user_duration":    ["p(95)<300"],
  },
};

const productDuration  = new Trend("product_duration",  true);
const userDuration     = new Trend("user_duration",     true);
const checkoutDuration = new Trend("checkout_duration", true);
const checkoutErrors   = new Rate("checkout_errors");

export default function () {
  const rand = Math.random();

  if (rand < 0.45) {
    const res = http.get(`${baseURL}/products`);
    productDuration.add(res.timings.duration);
    check(res, { "products up": (r) => r.status === 200 });

  } else if (rand < 0.75) {
    const res = http.get(`${baseURL}/users/${randomItem(USERS)}`);
    userDuration.add(res.timings.duration);
    check(res, { "user up": (r) => r.status === 200 });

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
    const ok = check(res, { "checkout ok": (r) => r.status === 201 });
    checkoutErrors.add(!ok);
  }

  sleep(0.1);
}
