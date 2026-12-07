#!/bin/bash
#
# Deploy Telegraf Toolkit in isolated synthetic environment
#
# This script deploys the Toolkit API + SPA and prepares the environment
# for isolated synthetic testing. It does NOT deploy to production.
#
# Usage:
#   ./scripts/deploy-synthetic.sh [options]
#
# Options:
#   --build-only    Build images without starting containers
#   --clean         Remove existing containers and volumes before deploy
#   --help          Show this help message

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

cd "$PROJECT_ROOT"

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m' # No Color

log_info() {
    echo -e "${GREEN}[INFO]${NC} $*"
}

log_warn() {
    echo -e "${YELLOW}[WARN]${NC} $*"
}

log_error() {
    echo -e "${RED}[ERROR]${NC} $*"
}

# Parse arguments
BUILD_ONLY=false
CLEAN=false

while [[ $# -gt 0 ]]; do
    case $1 in
        --build-only)
            BUILD_ONLY=true
            shift
            ;;
        --clean)
            CLEAN=true
            shift
            ;;
        --help)
            grep '^#' "$0" | sed 's/^# \?//'
            exit 0
            ;;
        *)
            log_error "Unknown option: $1"
            exit 1
            ;;
    esac
done

log_info "Starting Telegraf Toolkit synthetic deployment"
log_info "Project root: $PROJECT_ROOT"

# Check prerequisites
log_info "Checking prerequisites..."

if ! command -v docker &> /dev/null; then
    log_error "docker is not installed or not in PATH"
    exit 1
fi

if ! command -v docker-compose &> /dev/null && ! docker compose version &> /dev/null; then
    log_error "docker-compose is not installed or not in PATH"
    exit 1
fi

log_info "Docker version: $(docker --version)"
log_info "Docker Compose version: $(docker-compose --version 2>/dev/null || docker compose version)"

# Clean if requested
if [[ "$CLEAN" == true ]]; then
    log_warn "Cleaning existing containers and volumes..."
    docker-compose down -v 2>/dev/null || true
    docker-compose -f docker-compose.yml down -v 2>/dev/null || true
fi

# Build images
log_info "Building Docker images..."
if [[ "$BUILD_ONLY" == true ]]; then
    docker-compose build
    log_info "Build complete (containers not started)"
    exit 0
fi

docker-compose build

# Start services
log_info "Starting services..."
docker-compose up -d

# Wait for API to be healthy
log_info "Waiting for API to become healthy..."
MAX_WAIT=60
WAITED=0
while [[ $WAITED -lt $MAX_WAIT ]]; do
    if curl -sf http://localhost:8080/api/v1/health > /dev/null 2>&1; then
        log_info "API is healthy"
        break
    fi
    sleep 2
    WAITED=$((WAITED + 2))
    echo -n "."
done
echo

if [[ $WAITED -ge $MAX_WAIT ]]; then
    log_error "API did not become healthy within ${MAX_WAIT}s"
    log_error "Check logs with: docker-compose logs toolkit-api"
    exit 1
fi

# Show status
log_info "Deployment complete"
log_info ""
log_info "Services:"
docker-compose ps
log_info ""
log_info "API endpoint: http://localhost:8080"
log_info "Health check: http://localhost:8080/api/v1/health"
log_info ""
log_info "View logs: docker-compose logs -f"
log_info "Stop services: docker-compose down"
log_info "Clean everything: docker-compose down -v"