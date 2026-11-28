import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import type { ApprovalDecision } from "../api/types";
import type { LiveApproval } from "../hooks/useChatTurn";
import { CodeBlock } from "./CodeBlock";

interface ApprovalModalProps {
  approval: LiveApproval;
  onDecide: (decision: ApprovalDecision) => void;
  onCancel?: () => void;
}

/** Modale Corpus : opération d'écriture suspendue, compte à rebours, décision. */
export function ApprovalModal({ approval, onDecide, onCancel }: ApprovalModalProps) {
  const [remaining, setRemaining] = useState(() => secondsUntil(approval.expires_at));

  useEffect(() => {
    const timer = window.setInterval(() => setRemaining(secondsUntil(approval.expires_at)), 1000);
    return () => window.clearInterval(timer);
  }, [approval.expires_at]);

  const expired = approval.status === "pending" && remaining <= 0;
  const deciding = approval.status === "approving" || approval.status === "denying";
  const sent = approval.status === "sent";

  return createPortal(
    <div
      style={{
        position: "fixed",
        inset: 0,
        background: "var(--overlay)",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        zIndex: 100,
        padding: "var(--space-6)",
      }}
      role="presentation"
    >
      <div
        className="cp-modal cp-modal-sm"
        role="dialog"
        aria-modal="true"
        aria-labelledby="approval-title"
      >
        <div className="cp-modal-head">
          <div>
            <h2 id="approval-title" className="cp-modal-title">
              Approuver l'opération d'écriture
            </h2>
            <p className="cp-modal-desc">
              Le programme suspendu attend votre décision pour reprendre.
            </p>
          </div>
          <span
            className={`cp-badge${expired ? " cp-badge-danger" : " cp-badge-warning"}`}
            style={{ flex: "none", marginTop: "var(--space-3)" }}
          >
            <span className="cp-badge-dot" aria-hidden />
            {expired ? "expirée" : `expire dans ${formatCountdown(remaining)}`}
          </span>
        </div>
        <div className="cp-modal-body">
          <ul className="log-list" style={{ marginBottom: "var(--space-3)" }}>
            <li>{approval.tool}</li>
          </ul>
          <CodeBlock code={JSON.stringify(approval.args ?? {}, null, 2)} label="json" />
          {approval.error !== null && (
            <div className="cp-alert cp-alert-danger">
              <span className="cp-alert-title">Erreur de décision</span>
              <p>{approval.error}</p>
            </div>
          )}
        </div>
        <div className="cp-modal-foot">
          {sent ? (
            <span className="cp-msg-status">Décision transmise — le programme reprend…</span>
          ) : expired ? (
            <>
              <span className="cp-msg-status">La demande a expiré.</span>
              {onCancel !== undefined && (
                <button type="button" className="cp-btn cp-btn-danger" onClick={onCancel}>
                  Interrompre le tour
                </button>
              )}
            </>
          ) : (
            <>
              <button
                type="button"
                className="cp-btn cp-btn-ghost"
                disabled={deciding}
                onClick={() => onDecide("deny")}
              >
                Refuser
              </button>
              <button
                type="button"
                className="cp-btn cp-btn-primary"
                disabled={deciding}
                onClick={() => onDecide("approve")}
              >
                {approval.status === "approving" ? "Approbation…" : "Approuver"}
              </button>
            </>
          )}
        </div>
      </div>
    </div>,
    document.body,
  );
}

function secondsUntil(iso: string): number {
  const timestamp = Date.parse(iso);
  if (Number.isNaN(timestamp)) return 0;
  return Math.max(0, Math.ceil((timestamp - Date.now()) / 1000));
}

function formatCountdown(seconds: number): string {
  const minutes = Math.floor(seconds / 60);
  const rest = seconds % 60;
  return `${minutes}:${String(rest).padStart(2, "0")}`;
}
