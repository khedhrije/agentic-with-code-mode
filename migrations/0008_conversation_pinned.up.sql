-- Conversations épinglées : en tête du panneau latéral.
ALTER TABLE app.conversations ADD COLUMN pinned boolean NOT NULL DEFAULT false;
