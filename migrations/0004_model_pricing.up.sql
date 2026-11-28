-- Prix des modèles (USD par million de jetons, tarifs hors pleine heure)
-- et coût calculé par message assistant.
ALTER TABLE app.llm_models
    ADD COLUMN price_input_hit  numeric(10,4) NOT NULL DEFAULT 0,
    ADD COLUMN price_input_miss numeric(10,4) NOT NULL DEFAULT 0,
    ADD COLUMN price_output     numeric(10,4) NOT NULL DEFAULT 0,
    ADD COLUMN peak_multiplier  numeric(4,2)  NOT NULL DEFAULT 2.0;

ALTER TABLE app.messages
    ADD COLUMN cost_usd numeric(12,6) NOT NULL DEFAULT 0;
