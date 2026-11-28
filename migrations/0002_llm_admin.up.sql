-- Fournisseurs et modèles IA administrables.
CREATE TABLE app.llm_providers (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name       text NOT NULL UNIQUE,
    base_url   text NOT NULL,
    api_key    text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app.llm_models (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider_id uuid NOT NULL REFERENCES app.llm_providers (id) ON DELETE CASCADE,
    model_id    text NOT NULL,
    label       text NOT NULL DEFAULT '',
    enabled     boolean NOT NULL DEFAULT true,
    max_tokens  integer NOT NULL DEFAULT 8192,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider_id, model_id)
);

-- Pointeur unique vers le modèle actif (une seule ligne).
CREATE TABLE app.llm_settings (
    id           integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    active_model uuid REFERENCES app.llm_models (id) ON DELETE SET NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
