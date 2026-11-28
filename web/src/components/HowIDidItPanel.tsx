import { useState } from "react";
import type { GuardEvent, TurnTrace } from "../api/types";
import { formatBytes, formatCount, formatDuration } from "../utils/format";
import { CodeBlock } from "./CodeBlock";
import { MetricsBar } from "./MetricsBar";
import { ToolCallRow } from "./ToolCallRow";

interface HowIDidItPanelProps {
  trace: TurnTrace;
  defaultOpen?: boolean;
}

/** Le panneau n'est rendu que s'il y a du travail à montrer :
 *  recherches, descriptions, code, appels, approbations ou erreurs.
 *  Une réponse texte simple (sans outils) ne déclenche pas le panneau. */
export function HowIDidItPanel({ trace, defaultOpen = false }: HowIDidItPanelProps) {
  const [open, setOpen] = useState(defaultOpen);

  // Défensif : normaliser tous les tableaux pour ne jamais planter sur
  // un champ manquant.
  const searches = trace.searches ?? [];
  const describes = trace.describes ?? [];
  const code = trace.code ?? [];
  const toolCalls = trace.toolCalls ?? [];
  const approvals = trace.approvals ?? [];
  const guards = trace.guards ?? [];
  const costUSD = trace.costUSD ?? null;
  const model = trace.model ?? null;

  const discovered = searches.flatMap((search) => search.results);
  // Panneau visible seulement s'il y a du vrai travail (outils, code,
  // approbations, erreur) ou un verdict garde-fou notable
  // (rejet, blocage, confirmation). Les tours texte simples n'affichent
  // rien, même si la porte 1 a rendu son verdict.
  const hasRealWork =
    searches.length > 0 ||
    describes.length > 0 ||
    code.length > 0 ||
    toolCalls.length > 0 ||
    approvals.length > 0 ||
    trace.error != null;
  const hasGuardAlert = guards.some((g) => g.decision !== "pass" && g.decision !== "pass_notice");
  const hasWork = hasRealWork || hasGuardAlert;

  if (!hasWork) {
    return null;
  }

  const summary: string[] = [];
  if (discovered.length > 0) summary.push(`${discovered.length} outils`);
  if (toolCalls.length > 0) summary.push(`${toolCalls.length} appels`);

  return (
    <section className="trace">
      <div className="trace-summary">
        <button type="button" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
          {open ? "masquer" : "comment j'ai fait"}
        </button>
        {summary.length > 0 && <span>· {summary.join(" · ")}</span>}
      </div>

      {open && (
        <ol className="cp-steps trace-body">
          {guards.length > 0 && <GuardBadges guards={guards} />}
          {searches.map((search, index) => (
            <Step key={`s${index}`} state="done" label={`Rechercher « ${search.query} »`}>
              <span className="cp-step-detail">
                {search.results.length} résultat{search.results.length > 1 ? "s" : ""} ·{" "}
                {search.duration_ms} ms
              </span>
              {search.results.length > 0 && (
                <ul className="log-list trace-details">
                  {search.results.map((result) => (
                    <li key={result.name}>
                      {result.name} — {result.summary}
                    </li>
                  ))}
                </ul>
              )}
            </Step>
          ))}

          {describes.map((describe, index) => (
            <Step key={`d${index}`} state="done" label={`Décrire ${describe.names.length} outil${describe.names.length > 1 ? "s" : ""}`}>
              <span className="cp-step-detail">
                {describe.names.join(", ")} · {formatBytes(describe.bytes)}
              </span>
            </Step>
          ))}

          {code.map((codeEvent, index) => {
            const execution = trace.executions.find((e) => e.attempt === codeEvent.attempt);
            const state: StepState =
              execution === undefined ? "active" : execution.ok ? "done" : "error";
            return (
              <Step key={`c${index}`} state={state} label={`Exécuter le programme (tentative ${codeEvent.attempt})`}>
                <StepDetail trace={trace} attempt={codeEvent.attempt} />
              </Step>
            );
          })}

          {approvals.map((approval) => (
            <Step
              key={approval.approval_id}
              state={approvalState(approval)}
              label={`Approuver ${approval.tool}`}
            >
              <span className="cp-step-detail">{approvalDetail(approval)}</span>
            </Step>
          ))}

          {(trace.usage !== null || trace.turnMs !== null) && (
            <Step state="done" label="Répondre">
              <span className="cp-step-detail">
                {trace.usage !== null &&
                  `${formatCount(trace.usage.prompt_tokens)} jetons reçus · ${formatCount(
                    trace.usage.completion_tokens,
                  )} émis`}
                {trace.turnMs !== null && ` · tour en ${formatDuration(trace.turnMs)}`}
                {costUSD !== null && costUSD > 0 && ` · coût ${formatCost(costUSD)}`}
                {model !== null && model !== "" && ` · ${model}`}
              </span>
            </Step>
          )}
        </ol>
      )}

      {trace.error != null && (
        <div className="cp-alert cp-alert-danger">
          <span className="cp-alert-title">Erreur du tour</span>
          <p>{trace.error}</p>
        </div>
      )}
    </section>
  );
}

function StepDetail({ trace, attempt }: { trace: TurnTrace; attempt: number }) {
  const execution = (trace.executions ?? []).find((e) => e.attempt === attempt);
  const calls = trace.toolCalls ?? [];
  const codeBlocks = trace.code ?? [];
  return (
    <>
      {execution !== undefined && (
        <span className="cp-step-detail">
          {execution.ok ? "exécution réussie" : "échec"} ·{" "}
          {execution.metrics.tool_calls} appels · {formatDuration(execution.metrics.duration_ms)}
        </span>
      )}
      <div className="trace-details">
        <CodeBlock code={codeBlocks.find((c) => c.attempt === attempt)?.code ?? ""} label="javascript" />
        {calls.length > 0 && (
          <div className="trace-details">
            {calls.map((call) => (
              <ToolCallRow key={call.seq} call={call} />
            ))}
          </div>
        )}
        {execution !== undefined && execution.logs.length > 0 && (
          <ul className="log-list">
            {execution.logs.map((log, index) => (
              <li key={index}>{log}</li>
            ))}
          </ul>
        )}
        {execution !== undefined && execution.return != null && (
          <CodeBlock code={formatJson(execution.return)} label="json" />
        )}
        {execution !== undefined && <MetricsBar metrics={execution.metrics} />}
      </div>
    </>
  );
}

type StepState = "done" | "active" | "error" | "pending";

function Step({
  state,
  label,
  children,
}: {
  state: StepState;
  label: string;
  children?: React.ReactNode;
}) {
  return (
    <li className={`cp-step cp-step-${state}`}>
      <span className="cp-step-dot" aria-hidden>
        {state === "done" && (
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4">
            <path d="m5 12 5 5 9-10" strokeLinecap="round" strokeLinejoin="round" />
          </svg>
        )}
        {state === "error" && (
          <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4">
            <path d="M6 6l12 12M18 6 6 18" strokeLinecap="round" />
          </svg>
        )}
      </span>
      <div style={{ minWidth: 0, display: "flex", flexDirection: "column", gap: 2 }}>
        <span className="cp-step-label">{label}</span>
        {children}
      </div>
    </li>
  );
}

function approvalState(approval: { decision: string | null }): StepState {
  if (approval.decision === null) return "active";
  return approval.decision === "approve" ? "done" : "error";
}

function approvalDetail(approval: { decision: string | null }): string {
  if (approval.decision === null) return "en attente de décision";
  return approval.decision === "approve" ? "approuvée" : "refusée";
}

function formatJson(value: unknown): string {
  try {
    return JSON.stringify(value, null, 2) ?? "—";
  } catch {
    return "—";
  }
}

/** Verdicts garde-fou (portes 1 à 5), empilés verticalement et décalés
 *  juste à droite de la ligne de timeline pour ne pas la chevaucher.
 *  Les avis du juge restent en info-bulle ; seules les décisions
 *  notables (rejet, blocage, confirmation) affichent un texte. */
function GuardBadges({ guards }: { guards: GuardEvent[] }) {
  if (guards.length === 0) return null;
  const alerts = guards.filter(
    (g) => g.decision !== "pass" && g.decision !== "pass_notice" && g.notices.length > 0,
  );
  return (
    <li
      style={{
        display: "flex",
        flexDirection: "column",
        alignItems: "flex-start",
        gap: 4,
        // La ligne de timeline occupe x=9-11px : décaler juste après.
        paddingLeft: "14px",
        paddingBottom: "var(--space-3)",
        minWidth: 0,
      }}
    >
      <span className="cp-form-note" style={{ letterSpacing: "0.04em" }}>
        GARDE-FOUS
      </span>
      <div style={{ display: "flex", flexDirection: "column", alignItems: "flex-start", gap: 4 }}>
        {guards.map((g, i) => (
          <span
            key={i}
            title={`${g.gate} → ${g.decision}${g.reasons.length > 0 ? " (" + g.reasons.join(", ") + ")" : ""}${g.notices.length > 0 ? "\n" + g.notices.map((n) => n.text).join("\n") : ""}${g.degraded ? "\n[mode dégradé]" : ""}`}
            className={`cp-badge ${guardVariant(g.decision)}`}
            style={{ cursor: "help", fontFamily: "var(--font-mono, monospace)" }}
          >
            {guardSymbol(g.decision)} {gateLabel(g.gate)}
          </span>
        ))}
      </div>
      {alerts.map((g, i) => (
        <p
          key={i}
          style={{ margin: 0, fontSize: 12, lineHeight: "18px", color: "var(--ink-muted)" }}
        >
          {truncate(g.notices[0].text, 90)}
        </p>
      ))}
    </li>
  );
}

/** Coût USD lisible : micro-coûts en notation scientifique douce. */
function formatCost(cost: number): string {
  if (cost < 0.01) {
    return `$${cost.toFixed(5)}`;
  }
  if (cost < 1) {
    return `$${cost.toFixed(3)}`;
  }
  return `$${cost.toFixed(2)}`;
}

function truncate(text: string, max: number): string {
  return text.length > max ? text.slice(0, max - 1) + "…" : text;
}

function gateLabel(gate: string): string {
  switch (gate) {
    case "request": return "demande";
    case "static": return "analyse";
    case "code": return "code";
    case "toolcall": return "appels";
    case "result": return "résultat";
    case "final": return "réponse";
    default: return gate;
  }
}

function guardSymbol(decision: string): string {
  switch (decision) {
    case "pass": return "✓";
    case "pass_notice": return "✓";
    case "confirm": return "⚠";
    case "retry": return "↻";
    case "block":
    case "reject": return "✗";
    case "redact": return "▮";
    default: return "?";
  }
}

/** Variante sémantique Corpus pour une décision du garde-fou. */
function guardVariant(decision: string): string {
  switch (decision) {
    case "pass":
    case "pass_notice":
      return "cp-badge-success";
    case "confirm":
    case "retry":
      return "cp-badge-warning";
    case "block":
    case "reject":
      return "cp-badge-danger";
    case "redact":
      return "cp-badge-warning";
    default:
      return "";
  }
}
