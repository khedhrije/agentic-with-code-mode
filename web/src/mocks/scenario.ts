// Scénario simulé du tour de chat, rejoué tant que l'endpoint SSE n'est pas livré.
// Les événements utilisent exactement les types du vrai flux (SseEvent).

import type { ApprovalDecision, SseEvent } from "../api/types";

export interface ScenarioStep {
  /** Attente avant l'émission de l'événement. */
  waitMs: number;
  event: SseEvent;
}

export interface MockScenario {
  main: ScenarioStep[];
  afterApprove: ScenarioStep[];
  afterDeny: ScenarioStep[];
}

export interface MockReplay {
  run(): Promise<"completed" | "aborted">;
  resolveApproval(decision: ApprovalDecision): void;
}

const CUSTOMER = "C-1042";
const TICKET = "TCK-3391";
const INVOICE = "INV-2026-00871";
const GATE_TOOL = "crm.update_ticket_status";
const GATE_ARGS: Record<string, unknown> = {
  ticket: TICKET,
  status: "resolved",
  resolution: `Facture ${INVOICE} vérifiée et payée`,
};
const GATE_TTL_MS = 120_000;

/* ---------- Contenus scriptés ---------- */

const CODE_ATTEMPT_1 = [
  "// Commandes et facture en parallèle",
  "const [orders, invoice] = await Promise.all([",
  `  tools.crm.list_orders({ customer: "${CUSTOMER}", limit: 12 }),`,
  `  tools.billing.get_invoice({ ref: "${INVOICE}" }),`,
  "]);",
  "",
  "// Tickets ouverts (lecture seule)",
  `const tickets = await tools.crm.list_tickets({ customer: "${CUSTOMER}", status: "open" });`,
  "",
  "// Écriture : passe par l'approbation de l'opérateur",
  "await tools.crm.update_ticket_status({",
  `  ticket: "${TICKET}",`,
  '  status: "resolved",',
  `  resolution: "Facture ${INVOICE} vérifiée et payée",`,
  "});",
  "",
  "return { orders, invoice, tickets };",
].join("\n");

const CODE_ATTEMPT_2 = [
  "// Repli lecture seule — l'écriture a été refusée",
  "const [orders, invoice] = await Promise.all([",
  `  tools.crm.list_orders({ customer: "${CUSTOMER}", limit: 12 }),`,
  `  tools.billing.get_invoice({ ref: "${INVOICE}" }),`,
  "]);",
  "",
  `const tickets = await tools.crm.list_tickets({ customer: "${CUSTOMER}", status: "open" });`,
  "",
  "return { orders, invoice, tickets };",
].join("\n");

const EXEC_RETURN_1: Record<string, unknown> = {
  orders: { count: 12, total_eur: 18432.5, last: "CMD-77219" },
  invoice: { ref: INVOICE, status: "paid", amount_eur: 1490 },
  tickets: { open: 1, last: TICKET },
  ticket_updated: true,
};

const EXEC_RETURN_2: Record<string, unknown> = {
  orders: { count: 12, total_eur: 18432.5, last: "CMD-77219" },
  invoice: { ref: INVOICE, status: "paid", amount_eur: 1490 },
  tickets: { open: 1, last: TICKET },
};

const EXEC_LOGS_1: string[] = [
  "[sandbox] bac à sable démarré — 12 Mo de tas",
  "[tools] crm.list_orders → 48 211 o (240 ms)",
  "[tools] billing.get_invoice → 12 047 o (180 ms)",
  "[tools] crm.list_tickets → 3 302 o (95 ms)",
  "[tools] crm.update_ticket_status → approbation demandée",
  "[tools] crm.update_ticket_status → 512 o (610 ms)",
  "[sandbox] sérialisation — 190 o renvoyés au modèle",
];

const EXEC_LOGS_DENY_1: string[] = [
  "[sandbox] bac à sable démarré — 12 Mo de tas",
  "[tools] crm.list_orders → 48 211 o (240 ms)",
  "[tools] billing.get_invoice → 12 047 o (180 ms)",
  "[tools] crm.list_tickets → 3 302 o (95 ms)",
  "[erreur] crm.update_ticket_status : approbation refusée par l'opérateur",
  "[sandbox] programme interrompu — tentative 1",
];

const EXEC_LOGS_2: string[] = [
  "[sandbox] reprise en lecture seule — tentative 2",
  "[cache] billing.get_invoice → 12 047 o (0 ms)",
  "[tools] crm.list_orders → 48 211 o (210 ms)",
  "[tools] crm.list_tickets → 3 302 o (88 ms)",
  "[sandbox] sérialisation — 180 o renvoyés au modèle",
];

const ANSWER_APPROVE = [
  `## Récapitulatif — compte ${CUSTOMER}`,
  "",
  `**12 commandes** pour un total de **18 432,50 €**. La facture \`${INVOICE}\` (1 490,00 €) est **payée**.`,
  "",
  "| Élément | Détail |",
  "| --- | --- |",
  "| Commandes | 12 — total **18 432,50 €** |",
  "| Dernière | `CMD-77219` |",
  `| Facture | \`${INVOICE}\` — **payée** |`,
  `| Ticket | \`${TICKET}\` — **résolu** |`,
  "",
  `Le ticket \`${TICKET}\` est passé en résolu :`,
  "",
  "```js",
  "await tools.crm.update_ticket_status({",
  `  ticket: "${TICKET}",`,
  '  status: "resolved",',
  `  resolution: "Facture ${INVOICE} vérifiée et payée",`,
  "});",
  "```",
  "",
  "Volume traité en bac à sable : **934 Ko** — renvoyé au modèle : **190 o** (compression **×5 034**).",
].join("\n");

const ANSWER_DENY = [
  `## Récapitulatif — compte ${CUSTOMER} (lecture seule)`,
  "",
  `**12 commandes** pour un total de **18 432,50 €** ; facture \`${INVOICE}\` **payée**.`,
  "",
  `La mise à jour du ticket \`${TICKET}\` a été refusée : aucun statut n'a été modifié. Le repli s'est limité à la lecture.`,
  "",
  "Volume du repli : **546 Ko** traités — **180 o** renvoyés au modèle (compression **×3 105**).",
].join("\n");

/* ---------- Construction des étapes ---------- */

function step(waitMs: number, event: SseEvent): ScenarioStep {
  return { waitMs, event };
}

function jitter(base: number): number {
  return Math.round(base * (0.7 + Math.random() * 0.6));
}

function truncate(text: string, max: number): string {
  const clean = text.trim().replace(/\s+/g, " ");
  return clean.length <= max ? clean : `${clean.slice(0, max - 1)}…`;
}

function wordChunks(text: string, wordsPerChunk: number): string[] {
  const words = text.split(" ");
  const chunks: string[] = [];
  for (let i = 0; i < words.length; i += wordsPerChunk) {
    const last = i + wordsPerChunk >= words.length;
    const chunk = words.slice(i, i + wordsPerChunk).join(" ");
    chunks.push(last ? chunk : `${chunk} `);
  }
  return chunks;
}

function lineChunks(text: string, linesPerChunk: number): string[] {
  const lines = text.split("\n");
  const chunks: string[] = [];
  for (let i = 0; i < lines.length; i += linesPerChunk) {
    const group = lines.slice(i, i + linesPerChunk);
    const isLast = i + linesPerChunk >= lines.length;
    // Le \n final préserve les sauts de ligne à la concaténation des jetons.
    chunks.push(group.join("\n") + (isLast ? "" : "\n"));
  }
  return chunks;
}

function tokenSteps(
  text: string,
  options: { first?: number; per?: number; mode?: "words" | "lines" } = {},
): ScenarioStep[] {
  const { first = 320, per = 42, mode = "words" } = options;
  const chunks = mode === "lines" ? lineChunks(text, 2) : wordChunks(text, 3);
  return chunks.map((delta, index) => step(index === 0 ? first : jitter(per), { type: "token", delta }));
}

export function buildScenario(userContent: string): MockScenario {
  const echo = truncate(userContent, 72);
  const intro = `Consigne reçue : « ${echo} ».\n\nJe cherche les outils nécessaires — commandes, facture et ticket de support.`;

  const main: ScenarioStep[] = [
    ...tokenSteps(intro, { first: 420, per: 48 }),
    step(260, {
      type: "tool_search",
      query: "commandes facture client",
      duration_ms: 12,
      results: [
        { name: "crm.list_orders", summary: "Liste les commandes d'un client : statut, montant, dates." },
        { name: "billing.get_invoice", summary: "Récupère une facture par référence." },
      ],
    }),
    step(180, { type: "tool_describe", names: ["crm.list_orders", "billing.get_invoice"], bytes: 2100 }),
    step(320, { type: "token", delta: "Il me faut aussi le ticket de support — je complète la recherche. " }),
    step(240, {
      type: "tool_search",
      query: "ticket support mise à jour statut",
      duration_ms: 9,
      results: [
        { name: "crm.update_ticket_status", summary: "Met à jour le statut d'un ticket — écriture, approbation requise." },
        { name: "crm.list_tickets", summary: "Liste les tickets d'un client." },
      ],
    }),
    step(170, { type: "tool_describe", names: ["crm.update_ticket_status", "crm.list_tickets"], bytes: 1750 }),
    step(340, { type: "code", code: CODE_ATTEMPT_1, attempt: 1 }),
    step(200, { type: "tool_call", seq: 1, tool: "crm.list_orders", phase: "start", args: { customer: CUSTOMER, limit: 12 } }),
    step(120, { type: "tool_call", seq: 2, tool: "billing.get_invoice", phase: "start", args: { ref: INVOICE } }),
    step(140, { type: "tool_call", seq: 1, tool: "crm.list_orders", phase: "end", duration_ms: 240, bytes: 48211, error: null }),
    step(60, { type: "tool_call", seq: 2, tool: "billing.get_invoice", phase: "end", duration_ms: 180, bytes: 12047, error: null }),
    step(90, { type: "tool_call", seq: 3, tool: "crm.list_tickets", phase: "start", args: { customer: CUSTOMER, status: "open" } }),
    step(95, { type: "tool_call", seq: 3, tool: "crm.list_tickets", phase: "end", duration_ms: 95, bytes: 3302, error: null }),
    step(80, { type: "tool_call", seq: 4, tool: GATE_TOOL, phase: "start", args: GATE_ARGS }),
    // Porte d'approbation : le flux attend la décision de l'opérateur.
  ];

  const afterApprove: ScenarioStep[] = [
    step(500, { type: "tool_call", seq: 4, tool: GATE_TOOL, phase: "end", duration_ms: 610, bytes: 512, error: null }),
    step(260, {
      type: "execution_result",
      ok: true,
      attempt: 1,
      return: EXEC_RETURN_1,
      logs: EXEC_LOGS_1,
      metrics: { sandbox_in_bytes: 956_416, llm_out_bytes: 190, tool_calls: 4, duration_ms: 1240 },
    }),
    ...tokenSteps(ANSWER_APPROVE, { first: 380, per: 90, mode: "lines" }),
    step(140, {
      type: "done",
      message_id: crypto.randomUUID(),
      usage: { prompt_tokens: 3214, completion_tokens: 412, cache_hit_tokens: 2890 },
      turn_ms: 3260,
    }),
  ];

  const afterDeny: ScenarioStep[] = [
    step(420, { type: "tool_call", seq: 4, tool: GATE_TOOL, phase: "end", duration_ms: 890, bytes: 0, error: "approbation refusée par l'opérateur" }),
    step(240, {
      type: "execution_result",
      ok: false,
      attempt: 1,
      return: null,
      logs: EXEC_LOGS_DENY_1,
      metrics: { sandbox_in_bytes: 530_412, llm_out_bytes: 0, tool_calls: 3, duration_ms: 1010 },
    }),
    step(300, { type: "token", delta: "L'écriture a été refusée. Je produis un récapitulatif en lecture seule.\n\n" }),
    step(360, { type: "code", code: CODE_ATTEMPT_2, attempt: 2 }),
    step(150, { type: "tool_call", seq: 5, tool: "crm.list_orders", phase: "start", args: { customer: CUSTOMER, limit: 12 } }),
    step(210, { type: "tool_call", seq: 5, tool: "crm.list_orders", phase: "end", duration_ms: 210, bytes: 48211, error: null }),
    step(80, { type: "tool_call", seq: 6, tool: "crm.list_tickets", phase: "start", args: { customer: CUSTOMER, status: "open" } }),
    step(88, { type: "tool_call", seq: 6, tool: "crm.list_tickets", phase: "end", duration_ms: 88, bytes: 3302, error: null }),
    step(200, {
      type: "execution_result",
      ok: true,
      attempt: 2,
      return: EXEC_RETURN_2,
      logs: EXEC_LOGS_2,
      metrics: { sandbox_in_bytes: 558_900, llm_out_bytes: 180, tool_calls: 2, duration_ms: 620 },
    }),
    ...tokenSteps(ANSWER_DENY, { first: 360, per: 80, mode: "lines" }),
    step(140, {
      type: "done",
      message_id: crypto.randomUUID(),
      usage: { prompt_tokens: 3480, completion_tokens: 396, cache_hit_tokens: 3050 },
      turn_ms: 4180,
    }),
  ];

  return { main, afterApprove, afterDeny };
}

/* ---------- Lecteur du scénario ---------- */

const ABORT_SENTINEL = "__aborted__" as const;

export function createReplay(
  userContent: string,
  onEvent: (event: SseEvent) => void,
  signal: AbortSignal,
): MockReplay {
  const scenario = buildScenario(userContent);
  let resolveGate: (decision: ApprovalDecision) => void = () => {};
  const gate = new Promise<ApprovalDecision>((resolve) => {
    resolveGate = resolve;
  });

  async function play(steps: ScenarioStep[]): Promise<boolean> {
    for (const current of steps) {
      if (signal.aborted) return false;
      if (current.waitMs > 0 && !(await sleep(current.waitMs, signal))) return false;
      if (signal.aborted) return false;
      onEvent(current.event);
    }
    return true;
  }

  async function run(): Promise<"completed" | "aborted"> {
    if (!(await play(scenario.main))) return "aborted";
    if (signal.aborted) return "aborted";

    onEvent({
      type: "approval_required",
      approval_id: crypto.randomUUID(),
      tool: GATE_TOOL,
      args: GATE_ARGS,
      expires_at: new Date(Date.now() + GATE_TTL_MS).toISOString(),
    });

    const decision = await raceAbort(gate, signal);
    if (decision === ABORT_SENTINEL) return "aborted";

    const tail = decision === "approve" ? scenario.afterApprove : scenario.afterDeny;
    if (!(await play(tail))) return "aborted";
    return "completed";
  }

  return {
    run,
    resolveApproval: (decision) => {
      resolveGate(decision);
    },
  };
}

function sleep(ms: number, signal: AbortSignal): Promise<boolean> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve(false);
      return;
    }
    let timer = 0;
    const onAbort = () => {
      clearTimeout(timer);
      resolve(false);
    };
    timer = setTimeout(() => {
      signal.removeEventListener("abort", onAbort);
      resolve(true);
    }, ms);
    signal.addEventListener("abort", onAbort, { once: true });
  });
}

function raceAbort<T>(promise: Promise<T>, signal: AbortSignal): Promise<T | typeof ABORT_SENTINEL> {
  return new Promise((resolve) => {
    if (signal.aborted) {
      resolve(ABORT_SENTINEL);
      return;
    }
    const onAbort = () => resolve(ABORT_SENTINEL);
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then((value) => {
      signal.removeEventListener("abort", onAbort);
      resolve(value);
    });
  });
}
