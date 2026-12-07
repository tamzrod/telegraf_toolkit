import { useEffect, useState } from "react";
import {
  listRuntimes,
  getRuntime,
  getRuntimeLogs,
  getRuntimeStats,
  startRuntime,
  stopRuntime,
  restartRuntime,
  type Runtime,
  type RuntimeState,
  type RuntimeStatsResponse,
} from "../../api/runtime";
import { ApiError } from "../../api/client";
import { PageHeader } from "../../components/common/ModulePageParts";

/** Runtime state badge colors. */
const STATE_CLASSES: Record<RuntimeState, string> = {
  running: "bg-green-100 text-green-900",
  stopped: "bg-gray-200 text-gray-700",
  created: "bg-blue-100 text-blue-900",
  restarting: "bg-yellow-100 text-yellow-900",
  removing: "bg-orange-100 text-orange-900",
  exited: "bg-red-100 text-red-900",
  dead: "bg-red-200 text-red-900",
  unknown: "bg-gray-100 text-gray-600",
};

function StateBadge({ state }: { state: RuntimeState }) {
  return (
    <span
      className={`rounded px-2 py-0.5 text-xs font-medium ${STATE_CLASSES[state] || STATE_CLASSES.unknown}`}
    >
      {state}
    </span>
  );
}

/** Runtime list item. */
function RuntimeCard({
  runtime,
  onSelect,
}: {
  runtime: Runtime;
  onSelect: (id: string) => void;
}) {
  return (
    <div
      className="rounded border border-gray-300 bg-white p-4 shadow-sm hover:shadow-md transition-shadow cursor-pointer"
      onClick={() => onSelect(runtime.runtime_id)}
    >
      <div className="flex items-start justify-between">
        <div className="flex-1">
          <h3 className="text-lg font-semibold text-gray-900">
            {runtime.runtime_id}
          </h3>
          <p className="text-sm text-gray-600 mt-1">
            Generation {runtime.desired_generation} • Revision{" "}
            {runtime.revision_id.slice(0, 8)}
          </p>
        </div>
        <StateBadge state={runtime.state} />
      </div>

      <div className="mt-3 grid grid-cols-2 gap-2 text-sm">
        <div>
          <span className="text-gray-600">Agent:</span>{" "}
          <span className="font-mono text-gray-900">{runtime.agent_id}</span>
        </div>
        <div>
          <span className="text-gray-600">Restarts:</span>{" "}
          <span className="font-mono text-gray-900">{runtime.restart_count}</span>
        </div>
        {runtime.drifted && (
          <div className="col-span-2">
            <span className="inline-flex items-center rounded bg-yellow-100 px-2 py-0.5 text-xs font-medium text-yellow-900">
              ⚠ Drifted from desired state
            </span>
          </div>
        )}
        {runtime.last_error && (
          <div className="col-span-2">
            <span className="inline-flex items-center rounded bg-red-100 px-2 py-0.5 text-xs font-medium text-red-900">
              Error: {runtime.last_error}
            </span>
          </div>
        )}
      </div>

      <div className="mt-3 text-xs text-gray-500">
        Updated: {new Date(runtime.updated_at).toLocaleString()}
      </div>
    </div>
  );
}

/** Runtime detail view. */
function RuntimeDetail({
  runtimeId,
  onBack,
}: {
  runtimeId: string;
  onBack: () => void;
}) {
  const [runtime, setRuntime] = useState<Runtime | null>(null);
  const [logs, setLogs] = useState<string[]>([]);
  const [stats, setStats] = useState<RuntimeStatsResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [actionLoading, setActionLoading] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;

    async function load() {
      try {
        setLoading(true);
        setError(null);
        const rt = await getRuntime(runtimeId);
        if (!cancelled) {
          setRuntime(rt);
        }

        // Load logs and stats in parallel
        const [logsResp, statsResp] = await Promise.allSettled([
          getRuntimeLogs(runtimeId, 100),
          getRuntimeStats(runtimeId),
        ]);

        if (!cancelled) {
          if (logsResp.status === "fulfilled") {
            setLogs(logsResp.value.lines);
          }
          if (statsResp.status === "fulfilled") {
            setStats(statsResp.value);
          }
        }
      } catch (err) {
        if (!cancelled) {
          setError(err instanceof ApiError ? err.message : "Failed to load runtime");
        }
      } finally {
        if (!cancelled) {
          setLoading(false);
        }
      }
    }

    load();
    return () => {
      cancelled = true;
    };
  }, [runtimeId]);

  async function handleAction(action: "start" | "stop" | "restart") {
    if (!runtime) return;

    setActionLoading(action);
    try {
      const idempotencyKey = `${action}-${runtime.runtime_id}-${Date.now()}`;
      const request = { expected_generation: runtime.desired_generation };

      switch (action) {
        case "start":
          await startRuntime(runtime.runtime_id, request, idempotencyKey);
          break;
        case "stop":
          await stopRuntime(runtime.runtime_id, request, idempotencyKey);
          break;
        case "restart":
          await restartRuntime(runtime.runtime_id, request, idempotencyKey);
          break;
      }

      // Reload runtime after action
      const updated = await getRuntime(runtimeId);
      setRuntime(updated);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : `Failed to ${action} runtime`);
    } finally {
      setActionLoading(null);
    }
  }

  if (loading) {
    return (
      <div className="p-6">
        <div role="status" className="text-gray-600">Loading runtime...</div>
      </div>
    );
  }

  if (error) {
    return (
      <div className="p-6">
        <div role="alert" className="rounded bg-red-50 border border-red-200 p-4">
          <div className="text-red-900 font-medium">Error</div>
          <div className="text-red-700 text-sm mt-1">{error}</div>
        </div>
        <button
          onClick={onBack}
          className="mt-4 rounded bg-gray-200 px-4 py-2 text-sm font-medium text-gray-900 hover:bg-gray-300"
        >
          ← Back to list
        </button>
      </div>
    );
  }

  if (!runtime) {
    return (
      <div className="p-6">
        <div role="status" className="text-gray-600">Runtime not found</div>
        <button
          onClick={onBack}
          className="mt-4 rounded bg-gray-200 px-4 py-2 text-sm font-medium text-gray-900 hover:bg-gray-300"
        >
          ← Back to list
        </button>
      </div>
    );
  }

  return (
    <div className="p-6 space-y-6">
      <div className="flex items-center justify-between">
        <button
          onClick={onBack}
          className="rounded bg-gray-200 px-4 py-2 text-sm font-medium text-gray-900 hover:bg-gray-300"
        >
          ← Back to list
        </button>
        <div className="flex gap-2">
          {runtime.state === "stopped" && (
            <button
              onClick={() => handleAction("start")}
              disabled={actionLoading !== null}
              className="rounded bg-green-600 px-4 py-2 text-sm font-medium text-white hover:bg-green-700 disabled:opacity-50"
            >
              {actionLoading === "start" ? "Starting..." : "Start"}
            </button>
          )}
          {runtime.state === "running" && (
            <>
              <button
                onClick={() => handleAction("restart")}
                disabled={actionLoading !== null}
                className="rounded bg-yellow-600 px-4 py-2 text-sm font-medium text-white hover:bg-yellow-700 disabled:opacity-50"
              >
                {actionLoading === "restart" ? "Restarting..." : "Restart"}
              </button>
              <button
                onClick={() => handleAction("stop")}
                disabled={actionLoading !== null}
                className="rounded bg-red-600 px-4 py-2 text-sm font-medium text-white hover:bg-red-700 disabled:opacity-50"
              >
                {actionLoading === "stop" ? "Stopping..." : "Stop"}
              </button>
            </>
          )}
        </div>
      </div>

      <div className="rounded border border-gray-300 bg-white p-6">
        <div className="flex items-start justify-between">
          <div>
            <h2 className="text-2xl font-bold text-gray-900">
              {runtime.runtime_id}
            </h2>
            <p className="text-sm text-gray-600 mt-1">
              Generation {runtime.desired_generation}
            </p>
          </div>
          <StateBadge state={runtime.state} />
        </div>

        <div className="mt-6 grid grid-cols-2 gap-4 text-sm">
          <div>
            <div className="text-gray-600">Agent</div>
            <div className="font-mono text-gray-900">{runtime.agent_id}</div>
          </div>
          <div>
            <div className="text-gray-600">Revision</div>
            <div className="font-mono text-gray-900">{runtime.revision_id}</div>
          </div>
          <div>
            <div className="text-gray-600">Config Digest</div>
            <div className="font-mono text-xs text-gray-900">
              {runtime.config_digest}
            </div>
          </div>
          <div>
            <div className="text-gray-600">Restart Count</div>
            <div className="font-mono text-gray-900">{runtime.restart_count}</div>
          </div>
          {runtime.started_at && (
            <div>
              <div className="text-gray-600">Started</div>
              <div className="text-gray-900">
                {new Date(runtime.started_at).toLocaleString()}
              </div>
            </div>
          )}
          {runtime.observed_at && (
            <div>
              <div className="text-gray-600">Observed</div>
              <div className="text-gray-900">
                {new Date(runtime.observed_at).toLocaleString()}
              </div>
            </div>
          )}
        </div>

        {runtime.drifted && (
          <div className="mt-4 rounded bg-yellow-50 border border-yellow-200 p-3">
            <div className="text-sm font-medium text-yellow-900">
              ⚠ Runtime has drifted from desired state
            </div>
          </div>
        )}

        {runtime.last_error && (
          <div className="mt-4 rounded bg-red-50 border border-red-200 p-3">
            <div className="text-sm font-medium text-red-900">
              Last Error: {runtime.last_error}
            </div>
          </div>
        )}
      </div>

      {stats && (
        <div className="rounded border border-gray-300 bg-white p-6">
          <h3 className="text-lg font-semibold text-gray-900 mb-4">
            Resource Usage
            {stats.stale && (
              <span className="ml-2 text-xs font-normal text-gray-600">
                (stale)
              </span>
            )}
          </h3>
          <div className="grid grid-cols-2 gap-4 text-sm">
            {stats.cpu_percent !== undefined && (
              <div>
                <div className="text-gray-600">CPU</div>
                <div className="font-mono text-gray-900">
                  {stats.cpu_percent.toFixed(1)}%
                </div>
              </div>
            )}
            {stats.memory_bytes !== undefined && (
              <div>
                <div className="text-gray-600">Memory</div>
                <div className="font-mono text-gray-900">
                  {(stats.memory_bytes / 1024 / 1024).toFixed(1)} MB
                </div>
              </div>
            )}
            {stats.pids !== undefined && (
              <div>
                <div className="text-gray-600">Processes</div>
                <div className="font-mono text-gray-900">{stats.pids}</div>
              </div>
            )}
          </div>
        </div>
      )}

      {logs.length > 0 && (
        <div className="rounded border border-gray-300 bg-white p-6">
          <h3 className="text-lg font-semibold text-gray-900 mb-4">
            Recent Logs
          </h3>
          <div className="rounded bg-gray-900 p-4 max-h-96 overflow-auto">
            <pre className="text-xs text-gray-100 font-mono whitespace-pre-wrap">
              {logs.join("\n")}
            </pre>
          </div>
        </div>
      )}

      {runtime.operations && runtime.operations.length > 0 && (
        <div className="rounded border border-gray-300 bg-white p-6">
          <h3 className="text-lg font-semibold text-gray-900 mb-4">
            Recent Operations
          </h3>
          <div className="space-y-2">
            {runtime.operations.slice(0, 5).map((op) => (
              <div
                key={op.operation_id}
                className="rounded border border-gray-200 p-3 text-sm"
              >
                <div className="flex items-center justify-between">
                  <span className="font-medium text-gray-900">{op.kind}</span>
                  <span className="text-gray-600">
                    Generation {op.desired_generation}
                  </span>
                </div>
                <div className="mt-1 text-xs text-gray-600">
                  {op.state} • {new Date(op.requested_at).toLocaleString()}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}

/** Main Runtime Manager page. */
export function RuntimesPage() {
  const [runtimes, setRuntimes] = useState<Runtime[]>([]);
  const [selectedRuntimeId, setSelectedRuntimeId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;

    async function load() {
      try {
        setLoading(true);
        setError(null);
        const list = await listRuntimes();
        if (!cancelled) {
          setRuntimes(list);
        }
      } catch (err) {
        if (!cancelled) {
          setError(
            err instanceof ApiError ? err.message : "Failed to load runtimes",
          );
        }
      } finally {
        if (!cancelled) {
          setLoading(false);
        }
      }
    }

    load();
    return () => {
      cancelled = true;
    };
  }, []);

  if (selectedRuntimeId) {
    return (
      <RuntimeDetail
        runtimeId={selectedRuntimeId}
        onBack={() => setSelectedRuntimeId(null)}
      />
    );
  }

  return (
    <section aria-labelledby="runtimes-heading">
      <PageHeader
        id="runtimes-heading"
        title="Runtimes"
        scope="Isolated Telegraf runtimes: status, logs, restart and pinned image version."
        status="partial"
      />

      <div className="p-6">
        {loading && (
          <div role="status" className="text-gray-600">Loading runtimes...</div>
        )}

        {error && (
          <div role="alert" className="rounded bg-red-50 border border-red-200 p-4">
            <div className="text-red-900 font-medium">Error</div>
            <div className="text-red-700 text-sm mt-1">{error}</div>
          </div>
        )}

        {!loading && !error && runtimes.length === 0 && (
          <div role="status" className="rounded border border-gray-300 bg-white p-8 text-center">
            <div className="text-gray-600">No runtimes configured</div>
            <div className="text-sm text-gray-500 mt-2">
              Runtimes are created through the API with proper authorization.
            </div>
          </div>
        )}

        {!loading && !error && runtimes.length > 0 && (
          <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-3">
            {runtimes.map((runtime) => (
              <RuntimeCard
                key={runtime.runtime_id}
                runtime={runtime}
                onSelect={setSelectedRuntimeId}
              />
            ))}
          </div>
        )}
      </div>
    </section>
  );
}