import { useState } from "react";
import { useUsage, usageKindLabel, formatCost, formatQuantity, USAGE_PERIODS } from "../api/usage";
import { errorMessage } from "../api/http";

/** Page Profil : la consommation de l'agent, service par service.
 *  Chaque action metered (jetons de modèle, recherche web, lecture de
 *  page, synthèse vocale, transcription) alimente le registre — la
 *  page n'est qu'une restitution, jamais une estimation. */
export function ProfilePage() {
  const [hours, setHours] = useState<number>(24 * 7);
  const { data, isLoading, isError, error } = useUsage(hours);

  const totals = data?.totals ?? [];
  const byModel = data?.by_model ?? [];
  const total = data?.total ?? 0;
  const hasConsumption = totals.length > 0;

  return (
    <div className="cp-main page-fill">
      <div className="cp-main-head">
        <h1 className="cp-main-title">Profil — consommation</h1>
        <div className="cp-panel-actions">
          {USAGE_PERIODS.map((period) => (
            <button
              key={period.hours}
              type="button"
              className={`cp-btn cp-btn-sm${hours === period.hours ? " cp-btn-primary" : " cp-btn-ghost"}`}
              onClick={() => setHours(period.hours)}
              aria-pressed={hours === period.hours}
            >
              {period.label}
            </button>
          ))}
        </div>
      </div>
      <div className="cp-main-scroll" style={{ padding: "var(--space-6)" }}>
        <div style={{ maxWidth: 1080, margin: "0 auto", display: "flex", flexDirection: "column", gap: "var(--space-5)" }}>
          {isError && (
            <div className="cp-alert cp-alert-danger">
              <p>{errorMessage(error)}</p>
            </div>
          )}

          {/* ── Coût total ──────────────────────────────────────── */}
          <section className="cp-panel">
            <div className="cp-panel-body" style={{ display: "flex", alignItems: "center", gap: "var(--space-4)" }}>
              <div className="cp-stat" style={{ flex: 1 }}>
                <span className="cp-stat-label">Coût total sur la période</span>
                <span className="cp-stat-value">{formatCost(total)}</span>
              </div>
              <div style={{ display: "flex", gap: "var(--space-3)", flexWrap: "wrap" }}>
                {totals.map((t) => {
                  const kind = usageKindLabel(t.kind);
                  return (
                    <div key={t.kind} className="cp-stat" style={{ minWidth: 160 }}>
                      <span className="cp-stat-label">{kind.label}</span>
                      <span className="cp-stat-value" style={{ fontSize: 20 }}>{formatCost(t.cost_usd)}</span>
                    </div>
                  );
                })}
              </div>
            </div>
          </section>

          {/* ── Par service ─────────────────────────────────────── */}
          <section className="cp-panel">
            <div className="cp-panel-head">
              <h2 className="cp-panel-title">Par service</h2>
              <span className="cp-badge">{totals.length} service{totals.length > 1 ? "s" : ""}</span>
            </div>
            <div className="cp-panel-body">
              {isLoading && <p className="cp-msg-status">chargement…</p>}
              {!isLoading && !hasConsumption && (
                <div className="cp-empty">
                  <div className="cp-empty-title">Aucune consommation sur la période</div>
                  <p className="cp-empty-text">
                    Chaque tour de conversation, recherche web, lecture de page et échange
                    vocal sera compté ici.
                  </p>
                </div>
              )}
              {hasConsumption && (
                <div className="cp-table-wrap">
                  <div className="cp-table-scroll">
                    <table className="cp-table" style={{ minWidth: 560 }}>
                      <thead>
                        <tr>
                          <th>Service</th>
                          <th style={{ textAlign: "right" }}>Quantité</th>
                          <th style={{ textAlign: "right" }}>Appels</th>
                          <th style={{ textAlign: "right" }}>Coût</th>
                          <th style={{ width: "40%" }}>Part</th>
                        </tr>
                      </thead>
                      <tbody>
                        {totals.map((t) => {
                          const kind = usageKindLabel(t.kind);
                          const share = total > 0 ? (t.cost_usd / total) * 100 : 0;
                          return (
                            <tr key={t.kind}>
                              <td style={{ fontWeight: 600 }}>{kind.label}</td>
                              <td style={{ textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                                {formatQuantity(t.quantity, t.unit)} {kind.quantity}
                              </td>
                              <td style={{ textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                                {t.events.toLocaleString("fr-FR")}
                              </td>
                              <td style={{ textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                                {formatCost(t.cost_usd)}
                              </td>
                              <td>
                                <div className="cp-barlist">
                                  <div className="cp-barlist-row">
                                    <div className="cp-barlist-track">
                                      <div
                                        className="cp-barlist-bar"
                                        style={{ width: `${Math.max(share, share > 0 ? 2 : 0)}%` }}
                                      />
                                    </div>
                                    <span className="cp-barlist-meta">
                                      {share.toFixed(share < 10 ? 1 : 0)} %
                                    </span>
                                  </div>
                                </div>
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                </div>
              )}
            </div>
          </section>

          {/* ── Par modèle ──────────────────────────────────────── */}
          {byModel.length > 0 && (
            <section className="cp-panel">
              <div className="cp-panel-head">
                <h2 className="cp-panel-title">Par modèle</h2>
                <span className="cp-badge">{byModel.length}</span>
              </div>
              <div className="cp-panel-body">
                <div className="cp-table-wrap">
                  <div className="cp-table-scroll">
                    <table className="cp-table" style={{ minWidth: 480 }}>
                      <thead>
                        <tr>
                          <th>Modèle</th>
                          <th style={{ textAlign: "right" }}>Jetons</th>
                          <th style={{ textAlign: "right" }}>Coût</th>
                          <th style={{ width: "40%" }}>Part</th>
                        </tr>
                      </thead>
                      <tbody>
                        {byModel.map((m) => {
                          const llmTotal = totals.find((t) => t.kind === "llm")?.cost_usd ?? 1;
                          const share = llmTotal > 0 ? (m.cost_usd / llmTotal) * 100 : 0;
                          return (
                            <tr key={m.model}>
                              <td className="cp-td-mono">{m.model || "—"}</td>
                              <td style={{ textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                                {m.quantity.toLocaleString("fr-FR")}
                              </td>
                              <td style={{ textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                                {formatCost(m.cost_usd)}
                              </td>
                              <td>
                                <div className="cp-barlist">
                                  <div className="cp-barlist-row">
                                    <div className="cp-barlist-track">
                                      <div
                                        className="cp-barlist-bar"
                                        style={{ width: `${Math.max(share, share > 0 ? 2 : 0)}%` }}
                                      />
                                    </div>
                                    <span className="cp-barlist-meta">
                                      {share.toFixed(share < 10 ? 1 : 0)} %
                                    </span>
                                  </div>
                                </div>
                              </td>
                            </tr>
                          );
                        })}
                      </tbody>
                    </table>
                  </div>
                </div>
              </div>
            </section>
          )}

          <p className="cp-form-note" style={{ textAlign: "center" }}>
            Comptabilité exacte, jamais estimée : chaque appel metered est enregistré au
            moment où il réussit, aux tarifs de la configuration.
          </p>
        </div>
      </div>
    </div>
  );
}
