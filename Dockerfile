# Multi-stage build for Telegraf Toolkit API + SPA
# 
# This Dockerfile builds a single non-root image containing:
# - The Go API backend
# - The built React SPA (served by the API)
# 
# Security constraints:
# - Non-root user (UID 1001)
# - No Docker socket access
# - Read-only root filesystem where possible
# - No secrets baked in

# Stage 1: Build the SPA
FROM node:20-alpine AS ui-builder

WORKDIR /build/ui

# Copy package files
COPY ui/package*.json ./

# Install dependencies (locked versions)
RUN npm ci --only=production

# Copy UI source
COPY ui/ ./

# Build the SPA
RUN npm run build

# Stage 2: Build the Go API
FROM golang:1.23-alpine AS api-builder

WORKDIR /build

# Install git for go modules
RUN apk add --no-cache git

# Copy go mod files
COPY backend/go.mod backend/go.sum ./

# Download dependencies (locked versions)
RUN go mod download

# Copy backend source
COPY backend/ ./

# Build the API binary
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
    -ldflags='-w -s -extldflags "-static"' \
    -o /build/api \
    ./cmd/api

# Stage 3: Final runtime image
FROM alpine:3.19

# Install ca-certificates for HTTPS
RUN apk --no-cache add ca-certificates

# Create non-root user
RUN addgroup -g 1001 -S appgroup && \
    adduser -u 1001 -S appuser -G appgroup

# Create directories
WORKDIR /app

# Copy API binary from builder
COPY --from=api-builder /build/api /app/api

# Copy built SPA from UI builder
COPY --from=ui-builder /build/ui/dist /app/ui/dist

# Create data directory for metadata store (will be mounted as volume)
RUN mkdir -p /app/data && \
    chown -R appuser:appgroup /app

# Switch to non-root user
USER appuser

# Expose API port
EXPOSE 8080

# Health check
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider http://localhost:8080/api/v1/health || exit 1

# Run the API
ENTRYPOINT ["/app/api"]
CMD ["-addr", ":8080"]