/**
 * Runtime API types and client for the Telegraf Toolkit UI.
 *
 * These types mirror the backend runtime API responses. All requests are
 * authorized server-side; the UI never trusts its own state for security.
 */

import { requestJson } from "./client";

/** Runtime state as reported by the backend. */
export type RuntimeState =
  | "created"
  | "running"
  | "stopped"
  | "restarting"
  | "removing"
  | "exited"
  | "dead"
  | "unknown";

/** A single pin (revision reference) for a runtime. */
export type RuntimePin = {
  kind: string;
  logical_key: string;
  revision: number;
  content_hash: string;
};

/** An operation record for a runtime. */
export type RuntimeOperation = {
  operation_id: string;
  kind: string;
  desired_generation: number;
  state: string;
  requested_by: string;
  requested_at: string;
  updated_at: string;
  result?: string;
  error_code?: string;
  audit_id?: string;
  idempotency_key: string;
};

/** A runtime as returned by the API. */
export type Runtime = {
  runtime_id: string;
  agent_id: string;
  desired_generation: number;
  revision_id: string;
  config_digest: string;
  state: RuntimeState;
  drifted: boolean;
  observed_at?: string;
  started_at?: string;
  restart_count: number;
  exit_code: number;
  last_error?: string;
  secret_plan?: string[];
  pins?: RuntimePin[];
  created_by: string;
  updated_at: string;
  operations?: RuntimeOperation[];
};

/** Response from GET /api/v1/runtimes */
export type RuntimeListResponse = {
  runtimes: Runtime[];
};

/** Request to deploy a runtime (create or update). */
export type DeployRuntimeRequest = {
  pipeline_id: string;
  revision: number;
  secret_refs?: string[];
  expected_generation: number;
};

/** Response from runtime deploy/rollback/control operations. */
export type RuntimeOperationResult = {
  operation_id: string;
  operation: string;
  state: string;
  runtime_id: string;
  desired_generation: number;
  drifted: boolean;
  idempotency_key: string;
  result?: string;
  error_code?: string;
  observed_state?: string;
  observed_at?: string;
};

/** Request to control a runtime (start/stop/restart). */
export type ControlRuntimeRequest = {
  expected_generation: number;
  timeout_seconds?: number;
};

/** Logs response from GET /api/v1/runtimes/{id}/logs */
export type RuntimeLogsResponse = {
  runtime_id: string;
  lines: string[];
  truncated: boolean;
  total_bytes: number;
};

/** Stats response from GET /api/v1/runtimes/{id}/stats */
export type RuntimeStatsResponse = {
  runtime_id: string;
  cpu_percent?: number;
  memory_bytes?: number;
  network_rx_bytes?: number;
  network_tx_bytes?: number;
  block_read_bytes?: number;
  block_write_bytes?: number;
  pids?: number;
  stale: boolean;
  observed_at: string;
};

/** Audit event from GET /api/v1/runtimes/{id}/audit */
export type RuntimeAuditEvent = {
  actor: string;
  permission: string;
  runtime_id: string;
  operation_id?: string;
  desired_generation?: number;
  revision_id?: string;
  outcome: string;
  error_code?: string;
  at: string;
};

/** Response from GET /api/v1/runtimes/{id}/audit */
export type RuntimeAuditResponse = {
  events: RuntimeAuditEvent[];
};

/**
 * List all runtimes.
 * Requires: runtime.read permission.
 */
export async function listRuntimes(signal?: AbortSignal): Promise<Runtime[]> {
  const response = await requestJson<RuntimeListResponse>(
    "/runtimes",
    isRuntimeListResponse,
    { signal },
  );
  return response.runtimes;
}

/**
 * Get a single runtime by ID.
 * Requires: runtime.read permission.
 */
export async function getRuntime(
  runtimeId: string,
  signal?: AbortSignal,
): Promise<Runtime> {
  return requestJson<Runtime>(
    `/runtimes/${encodeURIComponent(runtimeId)}`,
    isRuntime,
    { signal },
  );
}

/**
 * Deploy a runtime (create or update).
 * Requires: runtime.deploy permission.
 */
export async function deployRuntime(
  request: DeployRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return requestJson<RuntimeOperationResult>(
    "/runtimes",
    isRuntimeOperationResult,
    {
      signal,
      method: "POST",
      body: request,
      headers: { "Idempotency-Key": idempotencyKey },
    },
  );
}

/**
 * Deploy a runtime update.
 * Requires: runtime.deploy permission.
 */
export async function updateRuntime(
  runtimeId: string,
  request: DeployRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return requestJson<RuntimeOperationResult>(
    `/runtimes/${encodeURIComponent(runtimeId)}/deploy`,
    isRuntimeOperationResult,
    {
      signal,
      method: "POST",
      body: request,
      headers: { "Idempotency-Key": idempotencyKey },
    },
  );
}

/**
 * Rollback a runtime to a previous revision.
 * Requires: runtime.deploy permission.
 */
export async function rollbackRuntime(
  runtimeId: string,
  request: DeployRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return requestJson<RuntimeOperationResult>(
    `/runtimes/${encodeURIComponent(runtimeId)}/rollback`,
    isRuntimeOperationResult,
    {
      signal,
      method: "POST",
      body: request,
      headers: { "Idempotency-Key": idempotencyKey },
    },
  );
}

/**
 * Start a runtime.
 * Requires: runtime.control permission.
 */
export async function startRuntime(
  runtimeId: string,
  request: ControlRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return controlRuntime(
    runtimeId,
    "start",
    request,
    idempotencyKey,
    signal,
  );
}

/**
 * Stop a runtime.
 * Requires: runtime.control permission.
 */
export async function stopRuntime(
  runtimeId: string,
  request: ControlRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return controlRuntime(
    runtimeId,
    "stop",
    request,
    idempotencyKey,
    signal,
  );
}

/**
 * Restart a runtime.
 * Requires: runtime.control permission.
 */
export async function restartRuntime(
  runtimeId: string,
  request: ControlRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return controlRuntime(
    runtimeId,
    "restart",
    request,
    idempotencyKey,
    signal,
  );
}

/**
 * Remove a runtime.
 * Requires: runtime.remove permission.
 */
export async function removeRuntime(
  runtimeId: string,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return requestJson<RuntimeOperationResult>(
    `/runtimes/${encodeURIComponent(runtimeId)}`,
    isRuntimeOperationResult,
    {
      signal,
      method: "DELETE",
      headers: { "Idempotency-Key": idempotencyKey },
    },
  );
}

/**
 * Get runtime logs.
 * Requires: runtime.logs permission.
 */
export async function getRuntimeLogs(
  runtimeId: string,
  tail?: number,
  since?: string,
  signal?: AbortSignal,
): Promise<RuntimeLogsResponse> {
  const params = new URLSearchParams();
  if (tail !== undefined) params.set("tail_lines", tail.toString());
  if (since !== undefined) params.set("since_unix", since);

  const query = params.toString();
  const path = `/runtimes/${encodeURIComponent(runtimeId)}/logs${query ? `?${query}` : ""}`;

  return requestJson<RuntimeLogsResponse>(
    path,
    isRuntimeLogsResponse,
    { signal },
  );
}

/**
 * Get runtime stats.
 * Requires: runtime.logs permission.
 */
export async function getRuntimeStats(
  runtimeId: string,
  signal?: AbortSignal,
): Promise<RuntimeStatsResponse> {
  return requestJson<RuntimeStatsResponse>(
    `/runtimes/${encodeURIComponent(runtimeId)}/stats`,
    isRuntimeStatsResponse,
    { signal },
  );
}

/**
 * Get runtime audit events.
 * Requires: audit.read permission.
 */
export async function getRuntimeAudit(
  runtimeId: string,
  signal?: AbortSignal,
): Promise<RuntimeAuditEvent[]> {
  const response = await requestJson<RuntimeAuditResponse>(
    `/runtimes/${encodeURIComponent(runtimeId)}/audit`,
    isRuntimeAuditResponse,
    { signal },
  );
  return response.events;
}

// Type guards for runtime API responses

function isRuntimeListResponse(value: unknown): value is RuntimeListResponse {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  if (!Array.isArray(obj.runtimes)) return false;
  return obj.runtimes.every(isRuntime);
}

function isRuntime(value: unknown): value is Runtime {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  return (
    typeof obj.runtime_id === "string" &&
    typeof obj.agent_id === "string" &&
    typeof obj.desired_generation === "number" &&
    typeof obj.revision_id === "string" &&
    typeof obj.config_digest === "string" &&
    typeof obj.state === "string" &&
    typeof obj.drifted === "boolean" &&
    typeof obj.restart_count === "number" &&
    typeof obj.exit_code === "number" &&
    typeof obj.created_by === "string" &&
    typeof obj.updated_at === "string"
  );
}

function isRuntimeOperationResult(value: unknown): value is RuntimeOperationResult {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  return (
    typeof obj.operation_id === "string" &&
    typeof obj.operation === "string" &&
    typeof obj.state === "string" &&
    typeof obj.runtime_id === "string" &&
    typeof obj.desired_generation === "number" &&
    typeof obj.drifted === "boolean" &&
    typeof obj.idempotency_key === "string"
  );
}

function isRuntimeLogsResponse(value: unknown): value is RuntimeLogsResponse {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  return (
    typeof obj.runtime_id === "string" &&
    Array.isArray(obj.lines) &&
    typeof obj.truncated === "boolean" &&
    typeof obj.total_bytes === "number"
  );
}

function isRuntimeStatsResponse(value: unknown): value is RuntimeStatsResponse {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  return (
    typeof obj.runtime_id === "string" &&
    typeof obj.stale === "boolean" &&
    typeof obj.observed_at === "string"
  );
}

function isRuntimeAuditResponse(value: unknown): value is RuntimeAuditResponse {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  if (!Array.isArray(obj.events)) return false;
  return obj.events.every(isRuntimeAuditEvent);
}

function isRuntimeAuditEvent(value: unknown): value is RuntimeAuditEvent {
  if (typeof value !== "object" || value === null) return false;
  const obj = value as Record<string, unknown>;
  return (
    typeof obj.actor === "string" &&
    typeof obj.permission === "string" &&
    typeof obj.runtime_id === "string" &&
    typeof obj.outcome === "string" &&
    typeof obj.at === "string"
  );
}

// Helper for control operations
async function controlRuntime(
  runtimeId: string,
  action: "start" | "stop" | "restart",
  request: ControlRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RuntimeOperationResult> {
  return requestJson<RuntimeOperationResult>(
    `/runtimes/${encodeURIComponent(runtimeId)}/${action}`,
    isRuntimeOperationResult,
    {
      signal,
      method: "POST",
      body: request,
      headers: { "Idempotency-Key": idempotencyKey },
    },
  );
}