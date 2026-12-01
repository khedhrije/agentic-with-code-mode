-- Recréé par 0006 en cas de retour arrière complet.
CREATE TABLE app.voice_settings (
    id         integer PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    enabled    boolean NOT NULL DEFAULT true,
    voice_id   text NOT NULL DEFAULT 'stella',
    updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO app.voice_settings (id, enabled, voice_id) VALUES (1, true, 'stella');
