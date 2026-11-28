CREATE SCHEMA IF NOT EXISTS app;

CREATE TABLE app.conversations (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    title         text NOT NULL DEFAULT '',
    model         text NOT NULL DEFAULT '',
    allowed_tools jsonb,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app.messages (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id    uuid NOT NULL REFERENCES app.conversations (id) ON DELETE CASCADE,
    role               text NOT NULL CHECK (role IN ('user', 'assistant', 'tool')),
    content            text NOT NULL DEFAULT '',
    tool_calls         jsonb,
    tool_call_id       text,
    prompt_tokens      integer NOT NULL DEFAULT 0,
    completion_tokens  integer NOT NULL DEFAULT 0,
    cache_hit_tokens   integer NOT NULL DEFAULT 0,
    cache_miss_tokens  integer NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX app_messages_conversation_idx ON app.messages (conversation_id, created_at);

CREATE TABLE app.executions (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id  uuid NOT NULL REFERENCES app.conversations (id) ON DELETE CASCADE,
    message_id       uuid REFERENCES app.messages (id) ON DELETE SET NULL,
    attempt          integer NOT NULL DEFAULT 1,
    code             text NOT NULL,
    status           text NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'ok', 'error', 'aborted')),
    error_kind       text,
    error_message    text,
    error_line       integer,
    return_value     jsonb,
    logs             text,
    sandbox_in_bytes bigint NOT NULL DEFAULT 0,
    llm_out_bytes    bigint NOT NULL DEFAULT 0,
    tool_call_count  integer NOT NULL DEFAULT 0,
    duration_ms      integer NOT NULL DEFAULT 0,
    started_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);

CREATE INDEX app_executions_conversation_idx ON app.executions (conversation_id, started_at);

CREATE TABLE app.tool_calls (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    execution_id uuid NOT NULL REFERENCES app.executions (id) ON DELETE CASCADE,
    seq          integer NOT NULL,
    server       text NOT NULL,
    tool_name    text NOT NULL,
    arguments    jsonb,
    result_bytes integer NOT NULL DEFAULT 0,
    duration_ms  integer NOT NULL DEFAULT 0,
    status       text NOT NULL CHECK (status IN ('ok', 'error', 'denied', 'expired')),
    approval_id  uuid,
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX app_tool_calls_execution_idx ON app.tool_calls (execution_id, seq);

CREATE TABLE app.approvals (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    conversation_id uuid NOT NULL REFERENCES app.conversations (id) ON DELETE CASCADE,
    execution_id    uuid REFERENCES app.executions (id) ON DELETE SET NULL,
    tool_name       text NOT NULL,
    arguments       jsonb,
    status          text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'approved', 'denied', 'expired', 'canceled')),
    expires_at  timestamptz NOT NULL,
    decided_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX app_approvals_conversation_idx ON app.approvals (conversation_id, created_at);
CREATE INDEX app_approvals_pending_idx ON app.approvals (status, expires_at) WHERE status = 'pending';

CREATE TABLE app.tool_catalog (
    server        text NOT NULL,
    tool_name     text NOT NULL,
    js_name       text NOT NULL,
    title         text NOT NULL DEFAULT '',
    description   text NOT NULL DEFAULT '',
    input_schema  jsonb,
    output_schema jsonb,
    read_only     boolean NOT NULL DEFAULT true,
    annotations   jsonb,
    search_vector tsvector GENERATED ALWAYS AS (
        to_tsvector('english',
            coalesce(server, '') || ' ' || coalesce(tool_name, '') || ' ' ||
            coalesce(title, '') || ' ' || coalesce(description, ''))
    ) STORED,
    synced_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (server, tool_name)
);

CREATE INDEX app_tool_catalog_js_name_idx ON app.tool_catalog (js_name);
CREATE INDEX app_tool_catalog_search_idx ON app.tool_catalog USING GIN (search_vector);
