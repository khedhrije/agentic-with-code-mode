-- Domaines externes approuvés pour l'outil http.request (mémoire de
-- capacité : approuvé une fois, approuvé durablement).
CREATE TABLE app.egress_domains (
    domain      text PRIMARY KEY,
    created_at  timestamptz NOT NULL DEFAULT now()
);
