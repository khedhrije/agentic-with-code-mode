import type { ExecutionMetrics } from "../api/types";
import { formatBytes, formatCount, formatDuration } from "../utils/format";

/** Volume traité dans le bac à sable, volume renvoyé au modèle, ratio. */
export function MetricsBar({ metrics }: { metrics: ExecutionMetrics }) {
  const ratio =
    metrics.llm_out_bytes > 0 ? metrics.sandbox_in_bytes / metrics.llm_out_bytes : null;
  const outShare =
    metrics.sandbox_in_bytes > 0
      ? Math.min(100, (metrics.llm_out_bytes / metrics.sandbox_in_bytes) * 100)
      : 0;

  return (
    <div className="volume">
      <div
        className="volume-track"
        title={`${formatCount(metrics.sandbox_in_bytes)} octets traités dans le bac à sable`}
      >
        <div className="volume-fill" style={{ width: "100%" }} />
      </div>
      <div
        className="volume-track"
        title={`${formatCount(metrics.llm_out_bytes)} octets renvoyés au modèle`}
      >
        <div className="volume-fill is-model" style={{ width: `${Math.max(outShare, 0.75)}%` }} />
      </div>
      <div className="volume-caption">
        <span>bac à sable {formatBytes(metrics.sandbox_in_bytes)}</span>
        <span>
          compression {ratio === null ? "—" : `×${formatCount(Math.round(ratio))}`}
          {ratio !== null && ` · modèle ${formatBytes(metrics.llm_out_bytes)}`}
        </span>
      </div>
      <div className="volume-caption">
        <span>
          {metrics.tool_calls} appel{metrics.tool_calls > 1 ? "s" : ""} ·{" "}
          {formatDuration(metrics.duration_ms)}
        </span>
      </div>
    </div>
  );
}
