import { useEffect, useRef, useState } from "react";
import {
  useActivateModel,
  useAdminLLM,
  useCreateModel,
  useDeleteModel,
  useToggleModel,
  useUpdateModel,
  type LLMModel,
} from "../api/admin";
import { useUpdateVoiceSettings, useVoiceSettings } from "../api/voice";
import { errorMessage } from "../api/http";
import { Modal } from "../components/Modal";
import { Select } from "../components/Select";

/** État d'une ligne de modèle dans la liste. */
function stateBadge(m: LLMModel, activeModel: string | null) {
  if (m.id === activeModel) {
    return (
      <span className="cp-badge cp-badge-accent">
        <span className="cp-badge-dot" /> par défaut
      </span>
    );
  }
  if (m.enabled) {
    return (
      <span className="cp-badge cp-badge-success">
        <span className="cp-badge-dot" /> activé
      </span>
    );
  }
  return <span className="cp-badge">désactivé</span>;
}

/** Administration : liste de modèles + modales (ajout, modification,
 *  suppression). Les fournisseurs sont déclarés en code, exposés en
 *  lecture seule. Les modèles activés alimentent le sélecteur du chat ;
 *  le modèle par défaut est utilisé sans sélection. */
export function AdminPage() {
  const overview = useAdminLLM();
  const createModel = useCreateModel();
  const updateModel = useUpdateModel();
  const toggleModel = useToggleModel();
  const deleteModel = useDeleteModel();
  const activateModel = useActivateModel();

  const [error, setError] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<LLMModel | null>(null);
  const [deleting, setDeleting] = useState<LLMModel | null>(null);

  const providers = overview.data?.providers ?? [];
  const models = overview.data?.models ?? [];
  const activeModel = overview.data?.active_model ?? null;

  const run = (fn: () => Promise<unknown>) => {
    setError(null);
    fn().catch((e) => setError(errorMessage(e)));
  };

  return (
    <div className="cp-main page-fill">
      <div className="cp-main-head">
        <h1 className="cp-main-title">Administration</h1>
        <span className="cp-badge">{models.length} modèle{models.length > 1 ? "s" : ""}</span>
      </div>
      <div className="cp-main-scroll" style={{ padding: "var(--space-6)" }}>
      <div style={{ maxWidth: 1080, margin: "0 auto", display: "flex", flexDirection: "column", gap: "var(--space-5)" }}>
      <p className="cp-form-note" style={{ margin: 0 }}>
        Modèles IA groupés par fournisseur. Les modèles <strong>activés</strong> apparaissent
        dans le sélecteur du chat (plusieurs à la fois) ; le modèle{" "}
        <strong>par défaut</strong> est celui utilisé sans sélection.
      </p>

      {error && (
        <div className="cp-alert cp-alert-danger" style={{ marginBottom: "var(--space-4)" }}>
          <p>{error}</p>
        </div>
      )}
      {overview.isError && (
        <div className="cp-alert cp-alert-danger">
          <p>{errorMessage(overview.error)}</p>
        </div>
      )}

      {/* ── Fournisseurs (registre code, lecture seule) ──────────── */}
      <section className="cp-panel" style={{ marginBottom: "var(--space-5)" }}>
        <div className="cp-panel-head">
          <h2 className="cp-panel-title">Fournisseurs</h2>
          <span className="cp-badge">{providers.length}</span>
        </div>
        <div className="cp-panel-body">
          {overview.isLoading && <p className="cp-msg-status">chargement…</p>}
          {!overview.isLoading && providers.length === 0 && (
            <p className="cp-msg-status">
              aucun fournisseur déclaré — ajoutez-en un dans la configuration (APP_LLM_PROVIDERS)
            </p>
          )}
          <div className="cp-grid-auto">
            {providers.map((p) => (
              <div key={p.name} className="cp-panel" style={{ padding: "var(--space-3)" }}>
                <div style={{ display: "flex", alignItems: "center", gap: "var(--space-2)" }}>
                  <span style={{ fontWeight: 600, fontSize: 14 }}>{p.name}</span>
                  <span className="cp-badge">
                    {models.filter((m) => m.provider === p.name).length} modèle
                    {models.filter((m) => m.provider === p.name).length > 1 ? "s" : ""}
                  </span>
                </div>
                <div className="cp-td-mono" style={{ marginTop: 4 }}>
                  {p.base_url}
                </div>
                <div className="cp-td-mono" style={{ marginTop: 2, opacity: 0.8 }}>
                  clé {p.api_key_masked || "—"}
                </div>
              </div>
            ))}
          </div>
        </div>
      </section>

      {/* ── Mode vocal ───────────────────────────────────────────── */}
      <VoiceSettingsPanel />

      {/* ── Modèles : liste + actions ────────────────────────────── */}
      <section className="cp-panel">
        <div className="cp-panel-head">
          <h2 className="cp-panel-title">Modèles</h2>
          <div className="cp-panel-actions">
            <span className="cp-badge">{models.length}</span>
            <button
              type="button"
              className="cp-btn cp-btn-primary cp-btn-sm"
              onClick={() => setCreating(true)}
              disabled={providers.length === 0}
              title={providers.length === 0 ? "Déclarez d'abord un fournisseur en code" : undefined}
            >
              Ajouter un modèle
            </button>
          </div>
        </div>
        <div className="cp-panel-body">
          {overview.isLoading && <p className="cp-msg-status">chargement…</p>}
          {!overview.isLoading && models.length === 0 && (
            <p className="cp-msg-status">aucun modèle — ajoutez-en un</p>
          )}
          {models.length > 0 && (
            <div className="cp-table-wrap">
              <div className="cp-table-scroll">
                <table className="cp-table" style={{ minWidth: 680 }}>
                  <thead>
                    <tr>
                      <th>Fournisseur</th>
                      <th>Modèle</th>
                      <th>Libellé</th>
                      <th style={{ textAlign: "right" }}>Max jetons</th>
                      <th>État</th>
                      <th>Prix /1M</th>
                      <th style={{ width: 60, textAlign: "right" }} aria-label="actions" />
                    </tr>
                  </thead>
                  <tbody>
                    {models.map((m) => (
                      <tr key={m.id}>
                        <td style={{ fontWeight: 600 }}>{m.provider}</td>
                        <td className="cp-td-mono">{m.model_id}</td>
                        <td>{m.label || "—"}</td>
                        <td style={{ textAlign: "right", fontVariantNumeric: "tabular-nums" }}>
                          {m.max_tokens.toLocaleString("fr-FR")}
                        </td>
                        <td>{stateBadge(m, activeModel)}</td>
                        <td className="cp-td-mono" style={{ fontSize: 11 }}>
                          {m.price_output > 0 || m.price_input_miss > 0 ? (
                            <>
                              in {m.price_input_miss} · out {m.price_output}
                              {m.price_input_hit > 0 && <> · hit {m.price_input_hit}</>}
                            </>
                          ) : (
                            <span style={{ color: "var(--ink-subtle)" }}>—</span>
                          )}
                        </td>
                        <td style={{ textAlign: "right" }}>
                          <ModelRowMenu
                            model={m}
                            isDefault={m.id === activeModel}
                            pending={activateModel.isPending || toggleModel.isPending || deleteModel.isPending}
                            onEdit={() => setEditing(m)}
                            onSetDefault={() => run(() => activateModel.mutateAsync(m.id))}
                            onToggle={() => run(() => toggleModel.mutateAsync({ id: m.id, enabled: !m.enabled }))}
                            onDelete={() => setDeleting(m)}
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            </div>
          )}
        </div>
      </section>

      {/* ── Modales ─────────────────────────────────────────────── */}
      {creating && (
        <CreateModelModal
          providers={providers.map((p) => p.name)}
          pending={createModel.isPending}
          onSubmit={(body) =>
            run(async () => {
              await createModel.mutateAsync(body);
              setCreating(false);
            })
          }
          onClose={() => setCreating(false)}
        />
      )}
      {editing !== null && (
        <EditModelModal
          model={editing}
          isDefault={editing.id === activeModel}
          pending={updateModel.isPending}
          onSubmit={(body) =>
            run(async () => {
              await updateModel.mutateAsync({ id: editing.id, ...body });
              setEditing(null);
            })
          }
          onClose={() => setEditing(null)}
        />
      )}
      {deleting !== null && (
        <Modal
          title="Supprimer le modèle"
          description={`${deleting.provider} · ${deleting.model_id}`}
          size="sm"
          onClose={() => setDeleting(null)}
          footer={
            <>
              <button type="button" className="cp-btn" onClick={() => setDeleting(null)}>
                Annuler
              </button>
              <button
                type="button"
                className="cp-btn cp-btn-danger"
                disabled={deleteModel.isPending}
                onClick={() =>
                  run(async () => {
                    await deleteModel.mutateAsync(deleting.id);
                    setDeleting(null);
                  })
                }
              >
                {deleteModel.isPending ? "Suppression…" : "Supprimer"}
              </button>
            </>
          }
        >
          <p style={{ margin: 0 }}>
            Le modèle disparaîtra du sélecteur du chat. Les conversations passées ne sont pas
            affectées.
          </p>
        </Modal>
      )}
      </div>
      </div>
    </div>
  );
}

/* ── Modale d'ajout ───────────────────────────────────────────────── */

/** Tarifs publiés connus (USD / 1M jetons, hors pleine heure). */
function knownPricing(modelId: string): { hit: string; miss: string; out: string } {
  const known: Record<string, [number, number, number]> = {
    "deepseek-flash": [0.003, 0.15, 0.6],
    "deepseek-v4-flash": [0.003, 0.15, 0.6],
    "deepseek-v4-flash-vision-exp": [0.003, 0.15, 0.6],
    "deepseek-v4-pro": [0.022, 0.66, 1.98],
  };
  const prices = known[modelId.trim().toLowerCase()];
  if (prices === undefined) return { hit: "", miss: "", out: "" };
  return { hit: String(prices[0]), miss: String(prices[1]), out: String(prices[2]) };
}

function PricingFields({
  hit,
  miss,
  out,
  peak,
  onHit,
  onMiss,
  onOut,
  onPeak,
}: {
  hit: string;
  miss: string;
  out: string;
  peak: string;
  onHit: (v: string) => void;
  onMiss: (v: string) => void;
  onOut: (v: string) => void;
  onPeak: (v: string) => void;
}) {
  return (
    <fieldset className="cp-form-group">
      <legend>Tarifs (USD / 1M jetons, hors pleine heure)</legend>
      <div className="cp-form-row">
        <label className="cp-form-field">
          Entrée cache hit
          <input
            className="cp-field"
            inputMode="decimal"
            placeholder="0.003"
            value={hit}
            onChange={(e) => onHit(e.target.value.replace(/[^0-9.]/g, ""))}
          />
        </label>
        <label className="cp-form-field">
          Entrée cache miss
          <input
            className="cp-field"
            inputMode="decimal"
            placeholder="0.15"
            value={miss}
            onChange={(e) => onMiss(e.target.value.replace(/[^0-9.]/g, ""))}
          />
        </label>
        <label className="cp-form-field">
          Sortie
          <input
            className="cp-field"
            inputMode="decimal"
            placeholder="0.60"
            value={out}
            onChange={(e) => onOut(e.target.value.replace(/[^0-9.]/g, ""))}
          />
        </label>
      </div>
      <label className="cp-form-field">
        Multiplicateur pleine heure (2 = double)
        <input
          className="cp-field"
          inputMode="decimal"
          value={peak}
          onChange={(e) => onPeak(e.target.value.replace(/[^0-9.]/g, ""))}
        />
      </label>
      <span className="cp-form-note">
        Pleine heure : lun-ven 01:00-04:00 et 06:00-10:00 UTC. Sans tarifs, la consommation
        n'est pas chiffrée.
      </span>
    </fieldset>
  );
}

const parsePrice = (v: string): number | undefined => {
  const n = Number.parseFloat(v);
  return Number.isFinite(n) && n >= 0 ? n : undefined;
};

function CreateModelModal({
  providers,
  pending,
  onSubmit,
  onClose,
}: {
  providers: string[];
  pending: boolean;
  onSubmit: (body: {
    provider: string;
    model_id: string;
    label: string;
    max_tokens: number;
    price_input_hit?: number;
    price_input_miss?: number;
    price_output?: number;
    peak_multiplier?: number;
  }) => void;
  onClose: () => void;
}) {
  const [provider, setProvider] = useState("");
  const [modelId, setModelId] = useState("");
  const [label, setLabel] = useState("");
  const [maxTokens, setMaxTokens] = useState("8192");
  const [hit, setHit] = useState("");
  const [miss, setMiss] = useState("");
  const [out, setOut] = useState("");
  const [peak, setPeak] = useState("2");

  // Pré-remplir les tarifs publiés quand on reconnaît le modèle.
  const applyKnown = (id: string) => {
    const known = knownPricing(id);
    setHit(known.hit);
    setMiss(known.miss);
    setOut(known.out);
  };

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (provider === "" || modelId.trim() === "") return;
    onSubmit({
      provider,
      model_id: modelId.trim(),
      label: label.trim(),
      max_tokens: Number.parseInt(maxTokens, 10) || 8192,
      price_input_hit: parsePrice(hit),
      price_input_miss: parsePrice(miss),
      price_output: parsePrice(out),
      peak_multiplier: parsePrice(peak),
    });
  };

  return (
    <Modal
      title="Ajouter un modèle"
      description="Rattaché à un fournisseur du registre, activé dès la création."
      onClose={onClose}
      footer={
        <>
          <button type="button" className="cp-btn" onClick={onClose}>
            Annuler
          </button>
          <button type="submit" form="create-model-form" className="cp-btn cp-btn-primary" disabled={pending}>
            {pending ? "Ajout…" : "Ajouter"}
          </button>
        </>
      }
    >
      <form id="create-model-form" className="cp-form" onSubmit={submit}>
        <label className="cp-form-field">
          Fournisseur
          <Select
            ariaLabel="Fournisseur"
            placeholder="Choisir…"
            options={providers.map((p) => ({ value: p, label: p }))}
            value={provider}
            onChange={setProvider}
          />
        </label>
        <label className="cp-form-field">
          Identifiant du modèle
          <input
            className="cp-field"
            placeholder="deepseek-v4-pro"
            value={modelId}
            onChange={(e) => {
              setModelId(e.target.value);
              applyKnown(e.target.value);
            }}
            required
          />
        </label>
        <label className="cp-form-field">
          Libellé affiché
          <input
            className="cp-field"
            placeholder="DeepSeek V4 Pro"
            value={label}
            onChange={(e) => setLabel(e.target.value)}
          />
        </label>
        <label className="cp-form-field">
          Jetons maximum par tour
          <input
            className="cp-field"
            inputMode="numeric"
            value={maxTokens}
            onChange={(e) => setMaxTokens(e.target.value.replace(/[^0-9]/g, ""))}
          />
        </label>
        <PricingFields
          hit={hit} miss={miss} out={out} peak={peak}
          onHit={setHit} onMiss={setMiss} onOut={setOut} onPeak={setPeak}
        />
      </form>
    </Modal>
  );
}

/* ── Modale d'édition ─────────────────────────────────────────────── */

function EditModelModal({
  model,
  isDefault,
  pending,
  onSubmit,
  onClose,
}: {
  model: LLMModel;
  isDefault: boolean;
  pending: boolean;
  onSubmit: (body: {
    label: string;
    max_tokens: number;
    enabled: boolean;
    price_input_hit?: number;
    price_input_miss?: number;
    price_output?: number;
    peak_multiplier?: number;
  }) => void;
  onClose: () => void;
}) {
  const [label, setLabel] = useState(model.label);
  const [maxTokens, setMaxTokens] = useState(String(model.max_tokens));
  const [enabled, setEnabled] = useState(model.enabled);
  const [hit, setHit] = useState(
    model.price_input_hit > 0 ? String(model.price_input_hit) : "",
  );
  const [miss, setMiss] = useState(
    model.price_input_miss > 0 ? String(model.price_input_miss) : "",
  );
  const [out, setOut] = useState(
    model.price_output > 0 ? String(model.price_output) : "",
  );
  const [peak, setPeak] = useState(String(model.peak_multiplier || 2));

  return (
    <Modal
      title="Modifier le modèle"
      description={`${model.provider} · ${model.model_id}${isDefault ? " (modèle par défaut)" : ""}`}
      onClose={onClose}
      footer={
        <>
          <button type="button" className="cp-btn" onClick={onClose}>
            Annuler
          </button>
          <button
            type="submit"
            form="edit-model-form"
            className="cp-btn cp-btn-primary"
            disabled={pending}
          >
            {pending ? "Enregistrement…" : "Enregistrer"}
          </button>
        </>
      }
    >
      <form
        id="edit-model-form"
        onSubmit={(e) => {
          e.preventDefault();
          onSubmit({
            label: label.trim(),
            max_tokens: Number.parseInt(maxTokens, 10) || model.max_tokens,
            enabled,
          });
        }}
        style={{ display: "flex", flexDirection: "column", gap: "var(--space-3)" }}
      >
        <label style={{ display: "flex", flexDirection: "column", gap: 6, fontSize: 13, fontWeight: 500 }}>
          Libellé affiché
          <input className="cp-field" value={label} onChange={(e) => setLabel(e.target.value)} />
        </label>
        <label style={{ display: "flex", flexDirection: "column", gap: 6, fontSize: 13, fontWeight: 500 }}>
          Jetons maximum par tour
          <input
            className="cp-field"
            inputMode="numeric"
            value={maxTokens}
            onChange={(e) => setMaxTokens(e.target.value.replace(/[^0-9]/g, ""))}
          />
        </label>
        <label
          style={{
            display: "flex",
            alignItems: "center",
            gap: "var(--space-2)",
            fontSize: 13,
            fontWeight: 500,
          }}
        >
          <input
            type="checkbox"
            checked={enabled}
            disabled={isDefault}
            onChange={(e) => setEnabled(e.target.checked)}
          />
          Activé {isDefault ? "(le modèle par défaut reste activé)" : "(visible dans le sélecteur du chat)"}
        </label>
        <PricingFields
          hit={hit} miss={miss} out={out} peak={peak}
          onHit={setHit} onMiss={setMiss} onOut={setOut} onPeak={setPeak}
        />
      </form>
    </Modal>
  );
}

/* ── Menu d'actions d'une ligne ─────────────────────────────────── */

function ModelRowMenu({
  model,
  isDefault,
  pending,
  onEdit,
  onSetDefault,
  onToggle,
  onDelete,
}: {
  model: LLMModel;
  isDefault: boolean;
  pending: boolean;
  onEdit: () => void;
  onSetDefault: () => void;
  onToggle: () => void;
  onDelete: () => void;
}) {
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onClick = (e: MouseEvent) => {
      if (ref.current !== null && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("mousedown", onClick);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("mousedown", onClick);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const act = (fn: () => void) => () => {
    setOpen(false);
    fn();
  };

  return (
    <div ref={ref} className="cp-menu-wrap" style={{ justifyContent: "flex-end" }}>
      <button
        type="button"
        className="cp-btn cp-btn-ghost cp-btn-sm"
        aria-label={`Actions sur ${model.model_id}`}
        aria-haspopup="menu"
        aria-expanded={open}
        disabled={pending}
        style={{ width: 30, padding: 0 }}
        onClick={() => setOpen((v) => !v)}
      >
        <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden>
          <circle cx="5" cy="12" r="1.8" />
          <circle cx="12" cy="12" r="1.8" />
          <circle cx="19" cy="12" r="1.8" />
        </svg>
      </button>
      {open && (
        <div className="cp-menu cp-menu-right" role="menu">
          <button type="button" className="cp-menu-item cp-menu-item-row" role="menuitem" onClick={act(onEdit)}>
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
              <path d="M11 4h5a4 4 0 0 1 4 4v5M4 19v-2l11-11 2 2-11 11H4Z" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            <span className="cp-menu-label">Modifier</span>
          </button>
          <button
            type="button"
            className="cp-menu-item cp-menu-item-row"
            role="menuitem"
            disabled={isDefault || !model.enabled}
            title={isDefault ? "Déjà modèle par défaut" : !model.enabled ? "Activez d'abord le modèle" : "Utilisé lorsque le chat ne choisit pas"}
            onClick={act(onSetDefault)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
              <path d="m5 13 4 4L19 7" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            <span className="cp-menu-label">Rendre par défaut</span>
          </button>
          <button
            type="button"
            className="cp-menu-item cp-menu-item-row"
            role="menuitem"
            disabled={isDefault}
            title={isDefault ? "Le modèle par défaut ne peut pas être désactivé" : undefined}
            onClick={act(onToggle)}
          >
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
              <path d="M12 3v4M5 7h14l-1.5 9a3 3 0 0 1-3 2.6h-5a3 3 0 0 1-3-2.6L5 7ZM9.5 11h.01M14.5 11h.01" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            <span className="cp-menu-label">{model.enabled ? "Désactiver" : "Activer"}</span>
          </button>
          <div className="cp-menu-sep" />
          <button type="button" className="cp-menu-item cp-menu-item-row is-danger" role="menuitem" onClick={act(onDelete)}>
            <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden>
              <path d="M4 7h16M9 7V5a1 1 0 0 1 1-1h4a1 1 0 0 1 1 1v2M6 7l1 13a1 1 0 0 0 1 1h8a1 1 0 0 0 1-1l1-13" strokeLinecap="round" strokeLinejoin="round" />
            </svg>
            <span className="cp-menu-label">Supprimer</span>
          </button>
        </div>
      )}
    </div>
  );
}


/** Réglages du mode vocal : activation et voix de synthèse. */
function VoiceSettingsPanel() {
  const settings = useVoiceSettings();
  const update = useUpdateVoiceSettings();
  const [error, setError] = useState<string | null>(null);

  const current = settings.data;

  const run = (fn: () => Promise<unknown>) => {
    setError(null);
    fn().catch((e) => setError(e instanceof Error ? e.message : "erreur"));
  };

  return (
    <section className="cp-panel">
      <div className="cp-panel-head">
        <h2 className="cp-panel-title">Mode vocal</h2>
        <div className="cp-panel-actions">
          <span className="cp-badge">{current?.enabled ? "activé" : "désactivé"}</span>
        </div>
      </div>
      <div className="cp-panel-body">
        {settings.isLoading && <p className="cp-msg-status">chargement…</p>}
        {error !== null && (
          <div className="cp-alert cp-alert-danger">
            <p>{error}</p>
          </div>
        )}
        {current !== undefined && (
          <div className="cp-form">
            <label
              className={`cp-check${update.isPending ? " is-disabled" : ""}`}
              style={{ alignSelf: "flex-start" }}
            >
              <input
                className="cp-check-input"
                type="checkbox"
                checked={current.enabled}
                disabled={update.isPending}
                onChange={(e) => run(() => update.mutateAsync({ enabled: e.target.checked }))}
              />
              <span className="cp-check-box" aria-hidden>
                <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2.4">
                  <path d="m5 12 5 5 9-10" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
              </span>
              <span className="cp-check-label">
                Activer le mode vocal (lecture des réponses, dictée au micro)
              </span>
            </label>
            <label className="cp-form-field" style={{ maxWidth: 320 }}>
              Voix de synthèse
              <Select
                ariaLabel="Voix de synthèse"
                options={[
                  { value: "stella", label: "Stella — voix féminine" },
                  { value: "tide", label: "Tide — voix masculine" },
                ]}
                value={current.voice_id}
                onChange={(voiceId) => run(() => update.mutateAsync({ voice_id: voiceId }))}
                disabled={update.isPending}
              />
            </label>
            <span className="cp-form-note">
              Tarifs : synthèse $0,45 / 10 000 caractères · transcription $0,116 / heure
              d'audio. Les identifiants viennent du fournisseur deepseek déclaré en code.
            </span>
          </div>
        )}
      </div>
    </section>
  );
}
