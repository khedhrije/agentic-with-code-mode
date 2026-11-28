import type { ToolCallRecord } from "../api/types";
import { formatBytes, formatDuration } from "../utils/format";

/** Ligne d'appel d'outil : mono compact, état en couleur d'encre. */
export function ToolCallRow({ call }: { call: ToolCallRecord }) {
  const failed = call.error !== undefined && call.error !== null;

  return (
    <div className="call-row">
      <span aria-hidden>{failed ? "✕" : call.ended ? "✓" : "…"}</span>
      <span className="call-tool">{call.tool}</span>
      <span>
        {call.durationMs !== undefined ? formatDuration(call.durationMs) : ""}
        {call.bytes !== undefined && call.bytes > 0 ? ` · ${formatBytes(call.bytes)}` : ""}
      </span>
      {failed && <span className="call-err" title={call.error ?? undefined}>{call.error}</span>}
    </div>
  );
}
