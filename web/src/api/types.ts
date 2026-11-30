// Types partagés, alignés à la main sur le contrat REST/SSE du backend.

/* ---------- REST : conversations ---------- */

export type MessageRole = "user" | "assistant";

export interface Conversation {
  id: string;
  title: string;
  model: string;
  allowed_tools: string[] | null;
  pinned: boolean;
  created_at: string;
  updated_at: string;
}

export interface ConversationListResponse {
  conversations: Conversation[];
}

/* ---------- REST : catalogue d'outils ---------- */

export interface ToolSummary {
  name: string;
  server: string;
  tool: string;
  title: string;
  description: string;
  read_only: boolean;
}

export interface ToolsResponse {
  tools: ToolSummary[];
}

export interface ToolDescribeResponse {
  typescript: string;
  names: string[];
}

/* ---------- REST : historique ---------- */

export interface ChatMessage {
  id: string;
  role: MessageRole;
  content: string;
  created_at: string;
}

export interface MessagesResponse {
  messages: ChatMessage[];
}

/* ---------- Flux SSE du chat ---------- */

export type SseEvent =
  | TokenEvent
  | ToolSearchEvent
  | ToolDescribeEvent
  | CodeEvent
  | ToolCallEvent
  | ExecutionResultEvent
  | ApprovalRequiredEvent
  | GuardEvent
  | ErrorEvent
  | DoneEvent;

/** Verdict d'une porte du garde-fou (porte 1 à 5). */
export interface GuardEvent {
  type: "guard";
  gate: string;
  decision: string;
  reasons: string[];
  probabilities: Record<string, number>;
  degraded: boolean;
  vigilance: boolean;
  notices: { code: string; text: string }[];
  latency_ms: number;
}

export interface TokenEvent {
  type: "token";
  delta: string;
}

export interface ToolSearchResult {
  name: string;
  summary: string;
}

export interface ToolSearchEvent {
  type: "tool_search";
  query: string;
  results: ToolSearchResult[];
  duration_ms: number;
}

export interface ToolDescribeEvent {
  type: "tool_describe";
  names: string[];
  bytes: number;
}

export interface CodeEvent {
  type: "code";
  code: string;
  attempt: number;
}

export type ToolCallPhase = "start" | "end";

export interface ToolCallEvent {
  type: "tool_call";
  seq: number;
  tool: string;
  phase: ToolCallPhase;
  args?: Record<string, unknown>;
  duration_ms?: number;
  bytes?: number;
  error?: string | null;
}

export interface ExecutionMetrics {
  sandbox_in_bytes: number;
  llm_out_bytes: number;
  tool_calls: number;
  duration_ms: number;
}

export interface ExecutionResultEvent {
  type: "execution_result";
  ok: boolean;
  attempt: number;
  return?: unknown;
  logs: string[];
  metrics: ExecutionMetrics;
}

export type ApprovalDecision = "approve" | "deny";

export interface ApprovalRequiredEvent {
  type: "approval_required";
  approval_id: string;
  tool: string;
  args: Record<string, unknown>;
  expires_at: string;
}

export interface ErrorEvent {
  type: "error";
  message: string;
}

export interface Usage {
  prompt_tokens: number;
  completion_tokens: number;
  cache_hit_tokens: number;
}

export interface DoneEvent {
  type: "done";
  message_id: string;
  usage: Usage;
  turn_ms: number;
  model?: string;
  cost_usd?: number;
}

/* ---------- Structures côté interface ---------- */

export interface ToolCallRecord {
  seq: number;
  tool: string;
  args?: Record<string, unknown>;
  ended: boolean;
  running: boolean;
  durationMs?: number;
  bytes?: number;
  error?: string | null;
}

export interface ApprovalRecord extends ApprovalRequiredEvent {
  decision: ApprovalDecision | null;
}

export type TurnStatus = "running" | "done" | "error" | "aborted";

/** Trace complète d'un tour : tout ce que le flux SSE a montré. */
export interface TurnTrace {
  status: TurnStatus;
  searches: ToolSearchEvent[];
  describes: ToolDescribeEvent[];
  code: CodeEvent[];
  toolCalls: ToolCallRecord[];
  executions: ExecutionResultEvent[];
  approvals: ApprovalRecord[];
  usage: Usage | null;
  turnMs: number | null;
  error: string | null;
  guards: GuardEvent[];
  costUSD: number | null;
  model: string | null;
}

/** Message affiché dans le fil : historique REST ou message produit localement. */
export interface DisplayMessage {
  id: string;
  role: MessageRole;
  content: string;
  created_at: string;
  trace?: TurnTrace;
  aborted?: boolean;
  errorMessage?: string;
}
