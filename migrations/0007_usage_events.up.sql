-- Registre de consommation : chaque service metered (llm, recherche
-- web, fetch, synthèse, transcription) y enregistre quantité et coût.
CREATE TABLE app.usage_events (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind            text NOT NULL CHECK (kind IN ('llm','web_search','web_fetch','tts','asr')),
    conversation_id uuid REFERENCES app.conversations (id) ON DELETE CASCADE,
    model           text NOT NULL DEFAULT '',
    quantity        numeric(14,3) NOT NULL DEFAULT 0,
    unit            text NOT NULL DEFAULT '',
    cost_usd        numeric(12,6) NOT NULL DEFAULT 0,
    detail          jsonb,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX idx_usage_conversation ON app.usage_events (conversation_id, created_at);
CREATE INDEX idx_usage_kind_time ON app.usage_events (kind, created_at);

-- Rattrapage : les coûts LLM déjà estampillés sur les messages
-- alimentent le registre.
INSERT INTO app.usage_events (kind, conversation_id, model, quantity, unit, cost_usd, detail, created_at)
SELECT 'llm', m.conversation_id, c.model,
       m.prompt_tokens + m.completion_tokens, 'tokens', m.cost_usd, NULL, m.created_at
FROM app.messages m
JOIN app.conversations c ON c.id = m.conversation_id
WHERE m.role = 'assistant' AND m.cost_usd > 0;
