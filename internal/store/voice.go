// Réglages du mode vocal : activation et voix de synthèse.

package store

import (
	"context"
)

// VoiceSettings is the single voice configuration row.
type VoiceSettings struct {
	Enabled bool   `db:"enabled" json:"enabled"`
	VoiceID string `db:"voice_id" json:"voice_id"`
}

// GetVoiceSettings returns the voice settings row (defaults on first
// read thanks to the migration seed).
func (s *Store) GetVoiceSettings(ctx context.Context) (*VoiceSettings, error) {
	var v VoiceSettings
	err := s.DB.GetContext(ctx, &v,
		`SELECT enabled, voice_id FROM app.voice_settings WHERE id = 1`)
	if err != nil {
		return nil, wrapDB("get voice settings", err)
	}
	return &v, nil
}

// UpdateVoiceSettings patches the voice settings (nil keeps value).
func (s *Store) UpdateVoiceSettings(ctx context.Context, enabled *bool, voiceID *string) (*VoiceSettings, error) {
	var v VoiceSettings
	err := s.DB.GetContext(ctx, &v,
		`UPDATE app.voice_settings SET
		   enabled = COALESCE($1, enabled),
		   voice_id = COALESCE(NULLIF($2, ''), voice_id),
		   updated_at = now()
		 WHERE id = 1
		 RETURNING enabled, voice_id`,
		enabled, voiceID)
	if err != nil {
		return nil, wrapDB("update voice settings", err)
	}
	return &v, nil
}
