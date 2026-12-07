# Telegraf Toolkit — Deployment Guide

This guide covers deploying the Telegraf Toolkit in isolated synthetic environments for testing and development.

## Overview

The Telegraf Toolkit consists of:
- **API + SPA**: Single container with Go backend and React frontend
- **Host Agent**: Separate deployable unit for Docker control (not included in API container)
- **Telegraf Runtimes**: Isolated collector containers managed by the agent

## Architecture

```
┌─────────────────────────────────────────┐
│  Docker Host                            │
│                                         │
│  ┌──────────────────────────────────┐  │
│  │  toolkit-api container           │  │
│  │  - Go API (port 8080)            │  │
│  │  - React SPA                     │  │
│  │  - Non-root user (1001)          │  │
│  │  - No Docker socket access       │  │
│  └──────────────────────────────────┘  │
│                                         │
│  ┌──────────────────────────────────┐  │
│  │  host-agent container            │  │
│  │  - Docker control                │  │
│  │  - UDS socket                    │  │
│  │  - Non-root user in docker group │  │
│  └──────────────────────────────────┘  │
│                                         │
│  ┌──────────────────────────────────┐  │
│  │  telegraf-runtime-* containers   │  │
│  │  - Isolated collectors           │  │
│  │  - Non-root user (999)           │  │
│  │  - Resource limits               │  │
│  └──────────────────────────────────┘  │
└─────────────────────────────────────────┘
```

## Prerequisites

- Docker 20.10+
- Docker Compose 2.0+
- 2GB free disk space
- 1GB free RAM

## Quick Start (Synthetic Deployment)

### 1. Build and Deploy

```bash
# Build images and start services
./scripts/deploy-synthetic.sh

# Or build only (without starting)
./scripts/deploy-synthetic.sh --build-only

# Clean and redeploy
./scripts/deploy-synthetic.sh --clean
```

### 2. Verify Deployment

```bash
# Check API health
curl http://localhost:8080/api/v1/health

# View logs
docker-compose logs -f toolkit-api

# Check container status
docker-compose ps
```

### 3. Access the UI

Open your browser to: http://localhost:8080

## Manual Deployment

### Build Images

```bash
# Build API + SPA image
docker-compose build

# Or build with no cache
docker-compose build --no-cache
```

### Start Services

```bash
# Start all services
docker-compose up -d

# Start specific service
docker-compose up -d toolkit-api

# View logs
docker-compose logs -f
```

### Stop Services

```bash
# Stop all services
docker-compose down

# Stop and remove volumes
docker-compose down -v

# Stop and remove everything (including images)
docker-compose down --rmi all -v
```

## Security Constraints

### API Container

- ✅ Non-root user (UID 1001)
- ✅ No Docker socket access
- ✅ Read-only root filesystem
- ✅ Resource limits enforced
- ✅ No secrets baked in
- ✅ Network isolation

### Runtime Containers

- ✅ Non-root user (UID 999, telegraf user)
- ✅ Read-only root filesystem
- ✅ No privileged mode
- ✅ No host namespaces (PID, IPC, network)
- ✅ Resource limits enforced
- ✅ Configuration mounted read-only
- ✅ Ownership labels enforced

### Agent Container

- ✅ Non-root user in docker group
- ✅ UDS socket only (no TCP)
- ✅ SO_PEERCRED authentication
- ✅ Operation allow-list enforced
- ✅ Digest-pinned images only

## Configuration

### Environment Variables

The API container accepts these environment variables:

- `TELEGRAF_TOOLKIT_ADDR`: Listen address (default: `:8080`)
- `TELEGRAF_TOOLKIT_METADATA_PATH`: SQLite metadata path (default: `/app/data/metadata.db`)
- `TELEGRAF_TOOLKIT_AGENT_ID`: Agent identifier (default: `agent-synthetic-001`)

### Volumes

- `/app/data`: Metadata store (persistent)
- `/app/config`: Configuration files (read-only)
- `/app/ui/dist`: Built SPA (baked into image)

### Resource Limits

Default limits (configurable in `docker-compose.yml`):

- API: 1.0 CPU, 512MB RAM
- Runtime: 0.5 CPU, 256MB RAM

## Testing

### Health Checks

```bash
# API health
curl http://localhost:8080/api/v1/health

# Expected response:
# {"status":"ok","service":"telegraf-toolkit-api",...}
```

### Runtime API

```bash
# List runtimes (requires authentication)
curl -H "Authorization: Bearer $TOKEN" \
  http://localhost:8080/api/v1/runtimes

# Get runtime details
curl -H "Authorization: Bearer $TOKEN" \
  http://localhost:8080/api/v1/runtimes/$RUNTIME_ID
```

### Logs

```bash
# API logs
docker-compose logs -f toolkit-api

# Runtime logs
docker logs telegraf-runtime-example
```

## Troubleshooting

### API Won't Start

```bash
# Check logs
docker-compose logs toolkit-api

# Check port availability
netstat -tlnp | grep 8080

# Check disk space
df -h
```

### Runtime Won't Start

```bash
# Check runtime logs
docker logs telegraf-runtime-example

# Check runtime configuration
docker inspect telegraf-runtime-example

# Verify image digest
docker image inspect docker.io/library/telegraf:1.40.1
```

### Permission Denied

```bash
# Check container user
docker exec telegraf-toolkit-api id

# Check volume permissions
ls -la /app/data
```

## Production Deployment

**⚠️ WARNING**: This guide is for synthetic testing only. Production deployment requires:

1. Human-reviewed configuration
2. Verified image digests
3. Proper secret management
4. TLS termination
5. Authentication setup
6. Backup strategy
7. Monitoring setup
8. Security review

See `docs/DEVELOPER_SETUP.md` and `docs/ARCHITECTURE.md` for production considerations.

## Cleanup

### Remove Everything

```bash
# Stop and remove all containers, volumes, and images
docker-compose down --rmi all -v --remove-orphans

# Remove build cache
docker builder prune -a

# Remove unused networks
docker network prune
```

### Remove Specific Service

```bash
# Remove API service
docker-compose rm -sf toolkit-api

# Remove runtime
docker-compose rm -sf telegraf-runtime-example
```

## References

- [Docker Documentation](https://docs.docker.com/)
- [Docker Compose Documentation](https://docs.docker.com/compose/)
- [Telegraf Documentation](https://docs.influxdata.com/telegraf/)
- Project `docs/ARCHITECTURE.md`
- Project `docs/DEVELOPER_SETUP.md`