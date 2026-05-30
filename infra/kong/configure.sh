#!/bin/sh
set -e

KONG_ADMIN=http://kong:8001

echo "Waiting for Kong admin API..."
until curl -sf "$KONG_ADMIN/status" > /dev/null; do
  sleep 2
done
echo "Kong is ready."

# Helper
create_service() {
  NAME=$1; URL=$2
  curl -sf -X POST "$KONG_ADMIN/services" \
    -d "name=$NAME" \
    -d "url=$URL" > /dev/null
  echo "Created service: $NAME -> $URL"
}

create_route() {
  SERVICE=$1; PATH=$2; NAME=$3
  curl -sf -X POST "$KONG_ADMIN/services/$SERVICE/routes" \
    -d "name=$NAME" \
    -d "paths[]=$PATH" \
    -d "strip_path=false" > /dev/null
  echo "Created route: $NAME ($PATH)"
}

# Services
create_service "user-service"         "http://user-service:8081"
create_service "product-service"      "http://product-service:8082"
create_service "order-service"        "http://order-service:8083"
create_service "payment-service"      "http://payment-service:8084"
create_service "notification-service" "http://notification-service:8085"

# Routes
create_route "user-service"         "/users"          "users-route"
create_route "product-service"      "/products"       "products-route"
create_route "order-service"        "/checkout"       "checkout-route"
create_route "notification-service" "/notifications"  "notifications-route"

echo "Kong configuration complete."
