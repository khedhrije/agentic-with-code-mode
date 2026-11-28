ALTER TABLE app.messages DROP COLUMN IF EXISTS cost_usd;
ALTER TABLE app.llm_models
    DROP COLUMN IF EXISTS price_input_hit,
    DROP COLUMN IF EXISTS price_input_miss,
    DROP COLUMN IF EXISTS price_output,
    DROP COLUMN IF EXISTS peak_multiplier;
