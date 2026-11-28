// Tour de chat : implémentation réelle (fetch streaming + parseur SSE)
// avec bascule automatique en mode démo si l'endpoint n'est pas livré
// (404/501, réponse non-SSE ou API injoignable).

import { createReplay } from "../mocks/scenario";
import { readSse, type SseMessage } from "../sse/parse";
import { apiUrl, http } from "./http";
import type { ApprovalDecision, SseEvent } from "./types";

export type ChatTurnOutcome = "done" | "failed" | "aborted";

export interface ChatStream {
  /** Se résout quand le tour est terminé. */
  readonly done: Promise<ChatTurnOutcome>;
  abort(): void;
  /** Transmet une décision d'approbation (POST réel, ou résolution locale en mode démo). */
  resolveApproval(approvalId: string, decision: ApprovalDecision): Promise<void>;
}

/** Levée quand l'endpoint n'existe pas encore → le tour est rejoué en mode démo. */
class ChatEndpointUnavailable extends Error {}

let demoMode = false;

export function isDemoMode(): boolean {
  return demoMode;
}

export function startChatTurn(
  conversationId: string,
  content: string,
  onEvent: (event: SseEvent) => void,
  modelId?: string,
): ChatStream {
  const controller = new AbortController();
  let replayResolveApproval: ((decision: ApprovalDecision) => void) | null = null;

  const runDemo = async (): Promise<ChatTurnOutcome> => {
    demoMode = true;
    const replay = createReplay(content, onEvent, controller.signal);
    replayResolveApproval = replay.resolveApproval;
    const outcome = await replay.run();
    return outcome === "aborted" ? "aborted" : "done";
  };

  const run = async (): Promise<ChatTurnOutcome> => {
    if (!demoMode) {
      try {
        return await streamReal(conversationId, content, onEvent, controller.signal, modelId);
      } catch (error) {
        const aborted =
          controller.signal.aborted || (error instanceof DOMException && error.name === "AbortError");
        if (aborted) return "aborted";
        if (error instanceof ChatEndpointUnavailable) {
          console.warn(`[chat] flux SSE indisponible (${error.message}) — rejeu du tour en mode démo`);
          return runDemo();
        }
        // L'endpoint existe mais a échoué : on ne masque pas une vraie panne.
        onEvent({ type: "error", message: error instanceof Error ? error.message : "échec du tour" });
        return "failed";
      }
    }
    return runDemo();
  };

  return {
    done: run(),
    abort: () => {
      controller.abort();
    },
    resolveApproval: async (approvalId, decision) => {
      if (demoMode) {
        replayResolveApproval?.(decision);
        return;
      }
      await http<void>(`/api/approvals/${encodeURIComponent(approvalId)}`, {
        method: "POST",
        body: JSON.stringify({ decision }),
      });
    },
  };
}

async function streamReal(
  conversationId: string,
  content: string,
  onEvent: (event: SseEvent) => void,
  signal: AbortSignal,
  modelId?: string,
): Promise<ChatTurnOutcome> {
  let response: Response;
  try {
    response = await fetch(apiUrl(`/api/conversations/${encodeURIComponent(conversationId)}/messages`), {
      method: "POST",
      headers: { "Content-Type": "application/json", Accept: "text/event-stream" },
      body: JSON.stringify(modelId === undefined ? { content } : { content, model_id: modelId }),
      signal,
    });
  } catch (cause) {
    if (signal.aborted) throw new DOMException("tour interrompu", "AbortError");
    throw new ChatEndpointUnavailable(`API injoignable (${cause instanceof Error ? cause.message : String(cause)})`);
  }

  if (response.status === 404 || response.status === 501) {
    throw new ChatEndpointUnavailable(`endpoint non livré (HTTP ${response.status})`);
  }
  if (!response.ok) {
    throw new Error(`endpoint chat : erreur HTTP ${response.status}`);
  }
  const contentType = response.headers.get("content-type") ?? "";
  if (!contentType.includes("text/event-stream")) {
    throw new ChatEndpointUnavailable(`réponse non SSE (${contentType === "" ? "sans type" : contentType})`);
  }
  if (response.body === null) {
    throw new Error("flux vide");
  }

  let sawError = false;
  for await (const message of readSse(response.body, signal)) {
    const event = toSseEvent(message);
    if (event === null) continue;
    onEvent(event);
    if (event.type === "error") sawError = true;
  }
  return sawError ? "failed" : "done";
}

/* ---------- Mapping message SSE → événement typé ---------- */

function asRecord(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

function asString(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

function asNumber(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

function asStringArray(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
}

function asArgs(value: unknown): Record<string, unknown> {
  const record = asRecord(value);
  return record ?? {};
}

function asOptionalArgs(value: unknown): Record<string, unknown> | undefined {
  return asRecord(value) ?? undefined;
}

function asLogs(value: unknown): string[] {
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
}

export function toSseEvent(message: SseMessage): SseEvent | null {
  let payload: unknown;
  try {
    payload = JSON.parse(message.data);
  } catch {
    console.warn(`[sse] données non JSON pour l'événement « ${message.event} »`);
    return null;
  }
  const record = asRecord(payload);
  if (record === null) return null;

  switch (message.event) {
    case "token": {
      const delta = asString(record.delta);
      return delta === null ? null : { type: "token", delta };
    }
    case "tool_search": {
      const rawResults = Array.isArray(record.results) ? record.results : [];
      const results = rawResults
        .map((item): { name: string; summary: string } | null => {
          const r = asRecord(item);
          if (r === null) return null;
          const name = asString(r.name);
          const summary = asString(r.summary);
          return name === null ? null : { name, summary: summary ?? "" };
        })
        .filter((item): item is { name: string; summary: string } => item !== null);
      return {
        type: "tool_search",
        query: asString(record.query) ?? "",
        results,
        duration_ms: asNumber(record.duration_ms) ?? 0,
      };
    }
    case "tool_describe":
      return {
        type: "tool_describe",
        names: asStringArray(record.names),
        bytes: asNumber(record.bytes) ?? 0,
      };
    case "code": {
      const code = asString(record.code);
      return code === null ? null : { type: "code", code, attempt: asNumber(record.attempt) ?? 1 };
    }
    case "tool_call": {
      const tool = asString(record.tool);
      const phase = asString(record.phase);
      const seq = asNumber(record.seq);
      if (tool === null || phase === null || (phase !== "start" && phase !== "end") || seq === null) {
        return null;
      }
      return {
        type: "tool_call",
        seq,
        tool,
        phase,
        args: phase === "start" ? asOptionalArgs(record.args) : undefined,
        duration_ms: asNumber(record.duration_ms) ?? undefined,
        bytes: asNumber(record.bytes) ?? undefined,
        error: asString(record.error),
      };
    }
    case "execution_result": {
      const rawMetrics = asRecord(record.metrics);
      const metrics = {
        sandbox_in_bytes: rawMetrics !== null ? asNumber(rawMetrics.sandbox_in_bytes) ?? 0 : 0,
        llm_out_bytes: rawMetrics !== null ? asNumber(rawMetrics.llm_out_bytes) ?? 0 : 0,
        tool_calls: rawMetrics !== null ? asNumber(rawMetrics.tool_calls) ?? 0 : 0,
        duration_ms: rawMetrics !== null ? asNumber(rawMetrics.duration_ms) ?? 0 : 0,
      };
      return {
        type: "execution_result",
        ok: record.ok === true,
        attempt: asNumber(record.attempt) ?? 1,
        return: "return" in record ? (record.return as unknown) : undefined,
        logs: asLogs(record.logs),
        metrics,
      };
    }
    case "approval_required": {
      const approvalId = asString(record.approval_id);
      const tool = asString(record.tool);
      const expiresAt = asString(record.expires_at);
      if (approvalId === null || tool === null || expiresAt === null) return null;
      return {
        type: "approval_required",
        approval_id: approvalId,
        tool,
        args: asArgs(record.args),
        expires_at: expiresAt,
      };
    }
    case "guard": {
      // Verdict d'une porte du garde-fou : {gate, decision, reasons,
      // probabilities, degraded, vigilance, notices, latency_ms}.
      const rawNotices = Array.isArray(record.notices) ? record.notices : [];
      const notices = rawNotices
        .map((item): { code: string; text: string } | null => {
          const n = asRecord(item);
          if (n === null) return null;
          return { code: asString(n.code) ?? "", text: asString(n.text) ?? "" };
        })
        .filter((item): item is { code: string; text: string } => item !== null);
      const rawProbs = asRecord(record.probabilities);
      const probabilities: Record<string, number> = {};
      if (rawProbs !== null) {
        for (const [key, value] of Object.entries(rawProbs)) {
          const num = asNumber(value);
          if (num !== null) probabilities[key] = num;
        }
      }
      return {
        type: "guard",
        gate: asString(record.gate) ?? "",
        decision: asString(record.decision) ?? "",
        reasons: asStringArray(record.reasons),
        probabilities,
        degraded: record.degraded === true,
        vigilance: record.vigilance === true,
        notices,
        latency_ms: asNumber(record.latency_ms) ?? 0,
      };
    }
    case "error": {
      const text = asString(record.message);
      return text === null ? null : { type: "error", message: text };
    }
    case "done": {
      const messageId = asString(record.message_id);
      if (messageId === null) return null;
      const rawUsage = asRecord(record.usage);
      const usage = {
        prompt_tokens: rawUsage !== null ? asNumber(rawUsage.prompt_tokens) ?? 0 : 0,
        completion_tokens: rawUsage !== null ? asNumber(rawUsage.completion_tokens) ?? 0 : 0,
        cache_hit_tokens: rawUsage !== null ? asNumber(rawUsage.cache_hit_tokens) ?? 0 : 0,
      };
      return {
        type: "done",
        message_id: messageId,
        usage,
        turn_ms: asNumber(record.turn_ms) ?? 0,
        model: asString(record.model) ?? undefined,
        cost_usd: asNumber(record.cost_usd) ?? undefined,
      };
    }
    default:
      console.warn(`[sse] événement inconnu « ${message.event} » — ignoré`);
      return null;
  }
}
