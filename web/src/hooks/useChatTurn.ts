// Machine à états du tour de chat : accumulation des jetons (re-rendu throttlé
// à 50 ms), trace structurée, approbation en attente, arrêt du tour.

import { useCallback, useEffect, useRef, useState } from "react";
import { isDemoMode, startChatTurn, type ChatStream, type ChatTurnOutcome } from "../api/chat";
import type { ApprovalDecision, ApprovalRequiredEvent, SseEvent, ToolCallRecord, TurnTrace } from "../api/types";

const FLUSH_INTERVAL_MS = 50;

/** État du tour en cours, tel qu'affiché dans le fil. */
export interface LiveTurn {
  intro: string;
  answer: string;
  trace: TurnTrace;
}

export interface LiveApproval extends ApprovalRequiredEvent {
  status: "pending" | "approving" | "denying" | "sent";
  error: string | null;
}

export interface TurnResult {
  conversationId: string;
  messageId: string;
  content: string;
  trace: TurnTrace;
  outcome: ChatTurnOutcome;
}

export function emptyTrace(): TurnTrace {
  return {
    status: "running",
    searches: [],
    describes: [],
    code: [],
    toolCalls: [],
    executions: [],
    approvals: [],
    usage: null,
    turnMs: null,
    error: null,
    guards: [],
    costUSD: null,
    model: null,
  };
}

export function applyTraceEvent(trace: TurnTrace, event: SseEvent): TurnTrace {
  switch (event.type) {
    case "token":
      return trace;
    case "tool_search":
      return { ...trace, searches: [...trace.searches, event] };
    case "tool_describe":
      return { ...trace, describes: [...trace.describes, event] };
    case "code":
      return { ...trace, code: [...trace.code, event] };
    case "guard":
      return { ...trace, guards: [...trace.guards, event] };
    case "tool_call":
      return { ...trace, toolCalls: upsertToolCall(trace.toolCalls, event) };
    case "execution_result":
      return { ...trace, executions: [...trace.executions, event] };
    case "approval_required":
      return { ...trace, approvals: [...trace.approvals, { ...event, decision: null }] };
    case "error":
      return { ...trace, error: event.message, status: "error" };
    case "done":
      return {
        ...trace,
        usage: event.usage,
        turnMs: event.turn_ms,
        costUSD: event.cost_usd ?? null,
        model: event.model ?? null,
        status: "done",
      };
    default:
      return trace;
  }
}

export function applyApprovalDecision(
  trace: TurnTrace,
  approvalId: string,
  decision: ApprovalDecision | null,
): TurnTrace {
  return {
    ...trace,
    approvals: trace.approvals.map((approval) =>
      approval.approval_id === approvalId ? { ...approval, decision } : approval,
    ),
  };
}

function upsertToolCall(calls: ToolCallRecord[], event: SseEvent & { type: "tool_call" }): ToolCallRecord[] {
  const index = calls.findIndex((call) => call.seq === event.seq);
  if (event.phase === "start") {
    const started: ToolCallRecord = {
      seq: event.seq,
      tool: event.tool,
      args: event.args,
      ended: false,
      running: true,
    };
    if (index === -1) return [...calls, started];
    const copy = [...calls];
    copy[index] = { ...copy[index], ...started };
    return copy;
  }
  const ended: ToolCallRecord = {
    seq: event.seq,
    tool: event.tool,
    ended: true,
    running: false,
    durationMs: event.duration_ms,
    bytes: event.bytes,
    error: event.error,
  };
  if (index === -1) return [...calls, ended];
  const copy = [...calls];
  copy[index] = { ...copy[index], ...ended };
  return copy;
}

export function useChatTurn() {
  const [busy, setBusy] = useState(false);
  const [live, setLive] = useState<LiveTurn | null>(null);
  const [approval, setApproval] = useState<LiveApproval | null>(null);
  const [demoActive, setDemoActive] = useState(false);

  const busyRef = useRef(false);
  const traceRef = useRef<TurnTrace>(emptyTrace());
  const introRef = useRef("");
  const answerRef = useRef("");
  // Un événement "d'interruption" (recherche, code, appel d'outil...) sépare
  // les segments de texte : ce qui précède devient l'intro/réflexion, ce qui
  // suit démarre une nouvelle réponse. Le dernier segment est la réponse.
  const interruptedRef = useRef(false);
  const messageIdRef = useRef<string | null>(null);
  const approvalRef = useRef<LiveApproval | null>(null);
  const streamRef = useRef<ChatStream | null>(null);
  const dirtyRef = useRef(false);
  const demoRef = useRef(false);
  const flushTimerRef = useRef<number | null>(null);

  const syncLive = useCallback(() => {
    setLive({ intro: introRef.current, answer: answerRef.current, trace: traceRef.current });
  }, []);

  const handleEvent = useCallback(
    (event: SseEvent) => {
      if (event.type === "token") {
        if (interruptedRef.current) {
          // Le texte accumulé depuis la dernière interruption devient la
          // réflexion ; le nouveau segment démarre la réponse.
          if (answerRef.current.length > 0) {
            introRef.current += (introRef.current ? "\n\n" : "") + answerRef.current;
          }
          answerRef.current = "";
          interruptedRef.current = false;
        }
        answerRef.current += event.delta;
        dirtyRef.current = true;
        return;
      }
      if (event.type !== "error") interruptedRef.current = true;
      if (event.type === "approval_required") {
        approvalRef.current = { ...event, status: "pending", error: null };
        setApproval(approvalRef.current);
      }
      if (event.type === "done") messageIdRef.current = event.message_id;
      traceRef.current = applyTraceEvent(traceRef.current, event);
      syncLive();
      if (!demoRef.current && isDemoMode()) {
        demoRef.current = true;
        setDemoActive(true);
      }
    },
    [syncLive],
  );

  const stopFlushLoop = useCallback(() => {
    if (flushTimerRef.current !== null) {
      window.clearInterval(flushTimerRef.current);
      flushTimerRef.current = null;
    }
  }, []);

  const startFlushLoop = useCallback(() => {
    if (flushTimerRef.current !== null) return;
    // Ne pousse le texte vers le rendu Markdown qu'au plus toutes les 50 ms.
    flushTimerRef.current = window.setInterval(() => {
      if (!dirtyRef.current) return;
      dirtyRef.current = false;
      syncLive();
    }, FLUSH_INTERVAL_MS);
  }, [syncLive]);

  const send = useCallback(
    async (conversationId: string, content: string, modelId?: string): Promise<TurnResult | null> => {
      if (busyRef.current) return null;
      busyRef.current = true;
      setBusy(true);

      introRef.current = "";
      answerRef.current = "";
      interruptedRef.current = false;
      messageIdRef.current = null;
      approvalRef.current = null;
      setApproval(null);
      traceRef.current = emptyTrace();
      dirtyRef.current = false;
      syncLive();
      startFlushLoop();

      const stream = startChatTurn(conversationId, content, handleEvent, modelId);
      streamRef.current = stream;

      let outcome: ChatTurnOutcome;
      try {
        outcome = await stream.done;
      } finally {
        stopFlushLoop();
      }

      const finalTrace: TurnTrace =
        outcome === "aborted" && traceRef.current.status === "running"
          ? { ...traceRef.current, status: "aborted" }
          : traceRef.current;

      const result: TurnResult = {
        conversationId,
        messageId: messageIdRef.current ?? `local-${crypto.randomUUID()}`,
        // Si le tour s'est terminé sans segment final (aucun événement
        // d'outil entre les jetons), tout le texte est la réponse.
        content: answerRef.current || introRef.current,
        trace: finalTrace,
        outcome,
      };

      traceRef.current = emptyTrace();
      approvalRef.current = null;
      setApproval(null);
      setLive(null);
      busyRef.current = false;
      setBusy(false);
      streamRef.current = null;
      return result;
    },
    [handleEvent, startFlushLoop, stopFlushLoop],
  );

  const decideApproval = useCallback(
    async (decision: ApprovalDecision): Promise<void> => {
      const current = approvalRef.current;
      const stream = streamRef.current;
      if (current === null || stream === null || current.status !== "pending") return;

      const deciding: LiveApproval = {
        ...current,
        status: decision === "approve" ? "approving" : "denying",
        error: null,
      };
      approvalRef.current = deciding;
      setApproval(deciding);

      try {
        await stream.resolveApproval(current.approval_id, decision);
        traceRef.current = applyApprovalDecision(traceRef.current, current.approval_id, decision);
        syncLive();
        const sent: LiveApproval = { ...current, status: "sent", error: null };
        approvalRef.current = sent;
        setApproval(sent);
        window.setTimeout(() => {
          if (approvalRef.current?.approval_id === current.approval_id) {
            approvalRef.current = null;
            setApproval(null);
          }
        }, 900);
      } catch (error) {
        const failed: LiveApproval = {
          ...current,
          status: "pending",
          error: error instanceof Error ? error.message : "échec de transmission de la décision",
        };
        approvalRef.current = failed;
        setApproval(failed);
      }
    },
    [syncLive],
  );

  const cancel = useCallback(() => {
    streamRef.current?.abort();
  }, []);

  useEffect(
    () => () => {
      streamRef.current?.abort();
      if (flushTimerRef.current !== null) window.clearInterval(flushTimerRef.current);
    },
    [],
  );

  return { busy, live, approval, demoActive, send, decideApproval, cancel };
}
