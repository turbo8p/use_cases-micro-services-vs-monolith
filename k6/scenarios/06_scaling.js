/**
 * Experiment 6: Independent Scaling
 *
 * Monolith:
 *   docker compose -f docker-compose.monolith.yml up --scale monolith=3
 *   BASE_URL=http://localhost:8080 k6 run k6/scenarios/06_scaling.js
 *
 * Microservices (scale only payment):
 *   docker compose -f docker-compose.microservices.yml up --scale payment-service=3
 *   BASE_URL=http://localhost:8000 k6 run k6/scenarios/06_scaling.js
 *
 * Observe CPU/memory per replica via: docker stats
 */
import http from "k6/http";
import { sleep, check } from "k6";
import { Trend } from "k6/metrics";
import { USERS, PRODUCTS, randomItem } from "../scripts/config.js";

const baseURL = __ENV.BASE_URL || "http://localhost:8080";

export const options = {
  stages: [
    { duration: "30s", target: 50  },
    { duration: "2m",  target: 200 },
    { duration: "30s", target: 0   },
  ],
  thresholds: {
    http_req_failed: ["rate<0.05"],
  },
};

const checkoutDuration = new Trend("checkout_duration", true);
const productDuration  = new Trend("product_duration",  true);

export default function () {
  if (Math.random() < 0.3) {
    const res = http.get(`${baseURL}/products`);
    productDuration.add(res.timings.duration);
    check(res, { "products ok": (r) => r.status === 200 });
  } else {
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
