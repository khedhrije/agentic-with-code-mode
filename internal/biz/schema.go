package biz

// DDL creates (or recreates) the demonstration business schema.
// It is owned by the seeder, not by golang-migrate: it is throwaway demo
// data, while the "app" schema in /migrations is real state.
const DDL = `
DROP SCHEMA IF EXISTS biz CASCADE;

CREATE SCHEMA biz;

CREATE TABLE biz.customers (
    id         bigserial PRIMARY KEY,
    first_name text NOT NULL,
    last_name  text NOT NULL,
    email      text NOT NULL UNIQUE,
    phone      text NOT NULL DEFAULT '',
    city       text NOT NULL DEFAULT '',
    country    text NOT NULL DEFAULT 'FR',
    segment    text NOT NULL DEFAULT 'retail' CHECK (segment IN ('retail', 'business', 'vip')),
    is_active  boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE biz.products (
    id         bigserial PRIMARY KEY,
    sku        text NOT NULL UNIQUE,
    name       text NOT NULL,
    category   text NOT NULL,
    unit_price double precision NOT NULL,
    stock      integer NOT NULL DEFAULT 0,
    is_active  boolean NOT NULL DEFAULT true
);

CREATE TABLE biz.orders (
    id           bigserial PRIMARY KEY,
    customer_id  bigint NOT NULL REFERENCES biz.customers (id),
    status       text NOT NULL CHECK (status IN ('pending', 'paid', 'shipped', 'delivered', 'cancelled', 'refunded')),
    total_amount double precision NOT NULL DEFAULT 0,
    currency     text NOT NULL DEFAULT 'EUR',
    channel      text NOT NULL DEFAULT 'web' CHECK (channel IN ('web', 'store', 'phone', 'partner')),
    note         text NOT NULL DEFAULT '',
    placed_at    timestamptz NOT NULL,
    shipped_at   timestamptz,
    delivered_at timestamptz
);

CREATE TABLE biz.order_items (
    id         bigserial PRIMARY KEY,
    order_id   bigint NOT NULL REFERENCES biz.orders (id) ON DELETE CASCADE,
    product_id bigint NOT NULL REFERENCES biz.products (id),
    quantity   integer NOT NULL,
    unit_price double precision NOT NULL,
    line_total double precision NOT NULL
);

CREATE TABLE biz.order_events (
    id         bigserial PRIMARY KEY,
    order_id   bigint NOT NULL REFERENCES biz.orders (id) ON DELETE CASCADE,
    event_type text NOT NULL CHECK (event_type IN ('created', 'payment_captured', 'fulfillment_started', 'shipped', 'delivered', 'cancelled', 'refund_issued', 'note_added')),
    payload    jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL
);

CREATE TABLE biz.tickets (
    id          bigserial PRIMARY KEY,
    customer_id bigint NOT NULL REFERENCES biz.customers (id),
    order_id    bigint REFERENCES biz.orders (id),
    subject     text NOT NULL,
    body        text NOT NULL DEFAULT '',
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'pending', 'resolved', 'closed')),
    priority    text NOT NULL DEFAULT 'normal' CHECK (priority IN ('low', 'normal', 'high', 'urgent')),
    assignee    text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL,
    resolved_at timestamptz
);

CREATE TABLE biz.ticket_messages (
    id         bigserial PRIMARY KEY,
    ticket_id  bigint NOT NULL REFERENCES biz.tickets (id) ON DELETE CASCADE,
    author     text NOT NULL CHECK (author IN ('customer', 'agent', 'system')),
    body       text NOT NULL,
    created_at timestamptz NOT NULL
);

CREATE TABLE biz.invoices (
    id             bigserial PRIMARY KEY,
    order_id       bigint NOT NULL UNIQUE REFERENCES biz.orders (id),
    invoice_number text NOT NULL UNIQUE,
    amount         double precision NOT NULL,
    tax_amount     double precision NOT NULL DEFAULT 0,
    status         text NOT NULL DEFAULT 'issued' CHECK (status IN ('draft', 'issued', 'paid', 'overdue', 'void')),
    issued_at      timestamptz NOT NULL,
    due_at         timestamptz NOT NULL,
    paid_at        timestamptz
);

CREATE TABLE biz.payments (
    id         bigserial PRIMARY KEY,
    invoice_id bigint NOT NULL REFERENCES biz.invoices (id) ON DELETE CASCADE,
    amount     double precision NOT NULL,
    method     text NOT NULL CHECK (method IN ('card', 'transfer', 'wallet')),
    status     text NOT NULL DEFAULT 'succeeded' CHECK (status IN ('succeeded', 'failed', 'refunded')),
    created_at timestamptz NOT NULL
);

CREATE TABLE biz.refunds (
    id         bigserial PRIMARY KEY,
    order_id   bigint NOT NULL REFERENCES biz.orders (id),
    amount     double precision NOT NULL,
    reason     text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL
);

CREATE TABLE biz.emails_sent (
    id       bigserial PRIMARY KEY,
    to_addr  text NOT NULL,
    subject  text NOT NULL,
    body     text NOT NULL,
    sent_at  timestamptz NOT NULL
);
`

// Indexes are created after seeding, once the data is in place.
const Indexes = `
CREATE INDEX biz_orders_customer_idx ON biz.orders (customer_id);
CREATE INDEX biz_orders_status_placed_idx ON biz.orders (status, placed_at DESC);
CREATE INDEX biz_orders_placed_idx ON biz.orders (placed_at DESC);
CREATE INDEX biz_order_items_order_idx ON biz.order_items (order_id);
CREATE INDEX biz_order_items_product_idx ON biz.order_items (product_id);
CREATE INDEX biz_order_events_order_idx ON biz.order_events (order_id, created_at);
CREATE INDEX biz_tickets_customer_idx ON biz.tickets (customer_id);
CREATE INDEX biz_tickets_status_idx ON biz.tickets (status, updated_at DESC);
CREATE INDEX biz_ticket_messages_ticket_idx ON biz.ticket_messages (ticket_id, created_at);
CREATE INDEX biz_invoices_status_idx ON biz.invoices (status, due_at);
CREATE INDEX biz_payments_invoice_idx ON biz.payments (invoice_id);
CREATE INDEX biz_refunds_order_idx ON biz.refunds (order_id);
CREATE INDEX biz_customers_lower_email_idx ON biz.customers (lower(email));
`
