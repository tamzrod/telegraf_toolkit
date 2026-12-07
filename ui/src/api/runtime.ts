/**
 * Runtime API types and client for the Telegraf Toolkit UI.
 *
 * These types mirror the backend runtime API responses. All requests are
 * authorized server-side; the UI never trusts its own state for security.
 */

import { requestJson, ApiError } from "./client";
import { getSessionToken } from "./session";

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
  started_at: string;
  finished_at?: string;
  error_code?: string;
  error_message?: string;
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

/** Request to create a new runtime. */
export type CreateRuntimeRequest = {
  runtime_id: string;
  image: string;
  config_digest: string;
  restart_policy: string;
  budget: {
    cpu_shares?: number;
    memory_bytes?: number;
    pids_limit?: number;
  };
  log_budget: {
    max_bytes: number;
    max_files: number;
  };
  secret_plan?: string[];
};

/** Request to update a runtime. */
export type UpdateRuntimeRequest = {
  desired_generation: number;
  image?: string;
  config_digest?: string;
  restart_policy?: string;
  budget?: {
    cpu_shares?: number;
    memory_bytes?: number;
    pids_limit?: number;
  };
  log_budget?: {
    max_bytes: number;
    max_files: number;
  };
  secret_plan?: string[];
};

/** Response from POST /api/v1/runtimes */
export type CreateRuntimeResponse = {
  runtime_id: string;
  desired_generation: number;
  state: RuntimeState;
};

/** Request to control a runtime (start/stop/restart). */
export type ControlRuntimeRequest = {
  desired_generation: number;
};

/** Response from runtime control operations. */
export type ControlRuntimeResponse = {
  runtime_id: string;
  desired_generation: number;
  state: RuntimeState;
};

/** Request to remove a runtime. */
export type RemoveRuntimeRequest = {
  desired_generation: number;
};

/** Response from DELETE /api/v1/runtimes/{id} */
export type RemoveRuntimeResponse = {
  runtime_id: string;
  state: "removed";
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
 * Create a new runtime.
 * Requires: runtime.deploy permission.
 */
export async function createRuntime(
  request: CreateRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<CreateRuntimeResponse> {
  const token = getSessionToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "Idempotency-Key": idempotencyKey,
  };
  if (token !== "") {
    headers.Authorization = `Bearer ${token}`;
  }

  const response = await fetch(`${API_BASE}/runtimes`, {
    method: "POST",
    headers,
    signal,
    body: JSON.stringify(request),
  });

  if (!response.ok) {
    throw new ApiError(`request failed with status ${response.status}`, {
      status: response.status,
      url: `${API_BASE}/runtimes`,
    });
  }

  return response.json() as Promise<CreateRuntimeResponse>;
}

/**
 * Update an existing runtime.
 * Requires: runtime.deploy permission.
 */
export async function updateRuntime(
  runtimeId: string,
  request: UpdateRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<Runtime> {
  const token = getSessionToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "Idempotency-Key": idempotencyKey,
  };
  if (token !== "") {
    headers.Authorization = `Bearer ${token}`;
  }

  const response = await fetch(
    `${API_BASE}/runtimes/${encodeURIComponent(runtimeId)}`,
    {
      method: "PUT",
      headers,
      signal,
      body: JSON.stringify(request),
    },
  );

  if (!response.ok) {
    throw new ApiError(`request failed with status ${response.status}`, {
      status: response.status,
      url: `${API_BASE}/runtimes/${runtimeId}`,
    });
  }

  return response.json() as Promise<Runtime>;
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
): Promise<ControlRuntimeResponse> {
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
): Promise<ControlRuntimeResponse> {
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
): Promise<ControlRuntimeResponse> {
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
  request: RemoveRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<RemoveRuntimeResponse> {
  const token = getSessionToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "Idempotency-Key": idempotencyKey,
  };
  if (token !== "") {
    headers.Authorization = `Bearer ${token}`;
  }

  const response = await fetch(
    `${API_BASE}/runtimes/${encodeURIComponent(runtimeId)}`,
    {
      method: "DELETE",
      headers,
      signal,
      body: JSON.stringify(request),
    },
  );

  if (!response.ok) {
    throw new ApiError(`request failed with status ${response.status}`, {
      status: response.status,
      url: `${API_BASE}/runtimes/${runtimeId}`,
    });
  }

  return response.json() as Promise<RemoveRuntimeResponse>;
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
  if (tail !== undefined) params.set("tail", tail.toString());
  if (since !== undefined) params.set("since", since);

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

// Helper for control operations
async function controlRuntime(
  runtimeId: string,
  action: "start" | "stop" | "restart",
  request: ControlRuntimeRequest,
  idempotencyKey: string,
  signal?: AbortSignal,
): Promise<ControlRuntimeResponse> {
  const token = getSessionToken();
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    "Idempotency-Key": idempotencyKey,
  };
  if (token !== "") {
    headers.Authorization = `Bearer ${token}`;
  }

  const response = await fetch(
    `${API_BASE}/runtimes/${encodeURIComponent(runtimeId)}/${action}`,
    {
      method: "POST",
      headers,
      signal,
      body: JSON.stringify(request),
    },
  );

  if (!response.ok) {
    throw new ApiError(`request failed with status ${response.status}`, {
      status: response.status,
      url: `${API_BASE}/runtimes/${runtimeId}/${action}`,
    });
  }

  return response.json() as Promise<ControlRuntimeResponse>;
}

const API_BASE = "/api/v1";