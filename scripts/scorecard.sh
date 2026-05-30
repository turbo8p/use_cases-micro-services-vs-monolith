#!/bin/bash
# Operational Burden Scorecard
# Counts measurable complexity metrics for monolith vs microservices.

set -e
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

echo "============================================"
echo "  Operational Burden Scorecard"
echo "============================================"
echo ""

# --- Monolith ---
echo "=== MONOLITH ==="

MONO_MODULES=$(find "$ROOT/monolith" -name "go.mod" | wc -l | tr -d ' ')
MONO_DOCKERFILES=$(find "$ROOT/monolith" -name "Dockerfile" | wc -l | tr -d ' ')
MONO_SERVICES=1
MONO_ENV_VARS=$(grep -E '^\s+[A-Z_]+:' "$ROOT/docker-compose.monolith.yml" | wc -l | tr -d ' ')
MONO_COMPOSE_FILES=1
MONO_GO_FILES=$(find "$ROOT/monolith" -name "*.go" | wc -l | tr -d ' ')
MONO_LINES=$(find "$ROOT/monolith" -name "*.go" -exec wc -l {} + 2>/dev/null | tail -1 | awk '{print $1}')

echo "  Go modules:         $MONO_MODULES"
echo "  Dockerfiles:        $MONO_DOCKERFILES"
echo "  Deployable units:   $MONO_SERVICES"
echo "  Env vars (compose): $MONO_ENV_VARS"
echo "  Docker Compose files: $MONO_COMPOSE_FILES"
echo "  Go source files:    $MONO_GO_FILES"
echo "  Total lines of Go:  $MONO_LINES"
echo "  DB connection pools: 1 (shared)"
echo "  Places to patch dep: 1 go.mod"
echo "  Places to upgrade Go: 1 Dockerfile"
echo "  CI/CD pipelines:    1"
echo ""

# --- Microservices ---
echo "=== MICROSERVICES ==="

MS_DIR="$ROOT/microservices"
MS_MODULES=$(find "$MS_DIR" -name "go.mod" | wc -l | tr -d ' ')
MS_DOCKERFILES=$(find "$MS_DIR" -name "Dockerfile" | wc -l | tr -d ' ')
MS_SERVICES=$(find "$MS_DIR" -mindepth 1 -maxdepth 1 -type d | wc -l | tr -d ' ')
MS_ENV_VARS=$(grep -E '^\s+[A-Z_]+:' "$ROOT/docker-compose.microservices.yml" | wc -l | tr -d ' ')
MS_COMPOSE_FILES=1
MS_GO_FILES=$(find "$MS_DIR" -name "*.go" | wc -l | tr -d ' ')
MS_LINES=$(find "$MS_DIR" -name "*.go" -exec wc -l {} + 2>/dev/null | tail -1 | awk '{print $1}')

echo "  Go modules:         $MS_MODULES"
echo "  Dockerfiles:        $MS_DOCKERFILES"
echo "  Deployable units:   $MS_SERVICES"
echo "  Env vars (compose): $MS_ENV_VARS"
echo "  Docker Compose files: $MS_COMPOSE_FILES"
echo "  Go source files:    $MS_GO_FILES"
echo "  Total lines of Go:  $MS_LINES"
echo "  DB connection pools: $MS_SERVICES (one per service)"
echo "  Places to patch dep: $MS_MODULES go.mod files"
echo "  Places to upgrade Go: $MS_DOCKERFILES Dockerfiles"
echo "  CI/CD pipelines:    $MS_SERVICES"
echo ""

# --- Comparison ---
echo "=== COMPARISON ==="
printf "  %-35s %12s %12s\n" "Metric" "Monolith" "Microservices"
printf "  %-35s %12s %12s\n" "------" "--------" "-------------"
printf "  %-35s %12s %12s\n" "Go modules"         "$MONO_MODULES"     "$MS_MODULES"
printf "  %-35s %12s %12s\n" "Dockerfiles"         "$MONO_DOCKERFILES" "$MS_DOCKERFILES"
printf "  %-35s %12s %12s\n" "Deployable services" "$MONO_SERVICES"    "$MS_SERVICES"
printf "  %-35s %12s %12s\n" "Env vars configured" "$MONO_ENV_VARS"    "$MS_ENV_VARS"
printf "  %-35s %12s %12s\n" "Dependency patch locs" "1"              "$MS_MODULES"
printf "  %-35s %12s %12s\n" "Go upgrade locations" "1"               "$MS_DOCKERFILES"
printf "  %-35s %12s %12s\n" "CI/CD pipelines"     "1"                "$MS_SERVICES"
printf "  %-35s %12s %12s\n" "Go source files"     "$MONO_GO_FILES"    "$MS_GO_FILES"
echo ""
echo "Note: microservices complexity multiplier = $(echo "$MS_MODULES / $MONO_MODULES" | bc)x on modules"
echo "============================================"
