import type { LLMModel } from "../api/admin";
import { Select } from "./Select";

interface ModelSelectProps {
  models: LLMModel[];
  activeModel: string | null;
  value: string;
  onChange: (modelId: string) => void;
  disabled?: boolean;
}

/** Sélecteur du modèle du tour : Select custom (menu vers le haut car
 *  situé dans la barre du bas), badge « défaut » sur le modèle par
 *  défaut. */
export function ModelSelect({ models, activeModel, value, onChange, disabled }: ModelSelectProps) {
  return (
    <Select
      ariaLabel="Modèle"
      title="Modèle utilisé pour ce tour"
      variant="compact"
      placement="top"
      align="right"
      placeholder="modèle par défaut"
      options={models.map((m) => ({
        value: m.id,
        label: `${m.provider} · ${m.label || m.model_id}`,
        badge: m.id === activeModel ? "défaut" : undefined,
      }))}
      value={value}
      onChange={onChange}
      disabled={disabled}
      icon={
        <svg
          viewBox="0 0 24 24"
          width="14"
          height="14"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.6"
          aria-hidden
        >
          <circle cx="12" cy="12" r="3" />
          <path
            d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.2 2.2M16.9 16.9l2.2 2.2M19.1 4.9l-2.2 2.2M7.1 16.9l-2.2 2.2"
            strokeLinecap="round"
          />
        </svg>
      }
    />
  );
}
