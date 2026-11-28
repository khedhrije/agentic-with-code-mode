import type { TurnTrace } from "../api/types";
import type { LiveTurn } from "../hooks/useChatTurn";
import { MarkdownContent } from "./CodeBlock";
import { HowIDidItPanel } from "./HowIDidItPanel";

/** Réponse de l'assistant en construction : narration, état, trace en direct. */
export function StreamingAnswer({ live }: { live: LiveTurn }) {
  const { trace, intro, answer } = live;
  const streaming = trace.status === "running";

  return (
    <div className="cp-msg cp-msg-has-avatar" aria-busy={streaming}>
      <span className="cp-avatar cp-avatar-assistant" aria-hidden>
        <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8">
          <path d="m8 6-5 6 5 6M16 6l5 6-5 6" strokeLinecap="round" strokeLinejoin="round" />
        </svg>
      </span>
      <div className="cp-msg-main">
        {streaming && (
          <div className={`cp-msg-status${trace.error !== null ? " is-danger" : ""}`}>
            <span className="cp-spinner" aria-hidden />
            {statusText(trace, answer)}
          </div>
        )}
        <div className="cp-msg-body">
          {intro !== "" && (
            <p>
              {intro}
              {streaming && answer === "" && <span className="cp-caret" aria-hidden />}
            </p>
          )}
          {answer !== "" && (
            <>
              <MarkdownContent text={answer} />
              {streaming && <span className="cp-caret" aria-hidden />}
            </>
          )}
        </div>
        <HowIDidItPanel trace={trace} defaultOpen />
      </div>
    </div>
  );
}

function statusText(trace: TurnTrace, answer: string): string {
  if (answer !== "") return "rédaction de la réponse…";
  if (trace.approvals.some((approval) => approval.decision === null)) return "attente de votre décision…";
  if (trace.executions.length > 0) return "préparation de la réponse…";
  if (trace.toolCalls.length > 0) {
    const ended = trace.toolCalls.filter((call) => call.ended).length;
    return `exécution — ${ended}/${trace.toolCalls.length} appels…`;
  }
  if (trace.code.length > 0) return `écriture du programme (tentative ${trace.code.length})…`;
  if (trace.searches.length > 0 || trace.describes.length > 0) return "recherche d'outils…";
  return "préparation…";
}
