-- v2 : les fournisseurs sont déclarés en code (registre de config) ;
-- les modèles référencent un fournisseur par son nom. Les tables de la
-- v2 initiale (fournisseurs en base) sont remplacées.
DROP TABLE IF EXISTS app.llm_settings;
DROP TABLE IF EXISTS app.llm_models;
DROP TABLE IF EXISTS app.llm_providers;

CREATE TABLE app.llm_models (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider   text NOT NULL,
    model_id   text NOT NULL,
    label      text NOT NULL DEFAULT '',
    enabled    boolean NOT NULL DEFAULT true,
    max_tokens integer NOT NULL DEFAULT 8192,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (provider, model_id)
);

CREATE TABLE app.llm_settings (
    id           integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    active_model uuid REFERENCES app.llm_models (id) ON DELETE SET NULL,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
