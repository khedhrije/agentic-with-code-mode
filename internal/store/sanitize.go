// Assainissement des textes persistés : la base est en UTF-8 et rejette
// les séquences invalides (SQLSTATE 22P05). Les contenus web ou binaires
// peuvent fuiter dans les messages d'erreur (corps de réponse,
// téléchargement interrompu) — ils sont nettoyés à la frontière du
// store, jamais en amont.

package store

import (
	"strings"
)

// sanitizeText returns a valid-UTF-8, NUL-free version of s: invalid
// bytes are dropped, NUL bytes (also rejected by Postgres) removed.
func sanitizeText(s string) string {
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", "")
	}
	return strings.ToValidUTF8(s, "")
}

// SanitizeError cleans the kind/message pair of an execution outcome.
func SanitizeError(e *RunErrorInfo) *RunErrorInfo {
	if e == nil {
		return nil
	}
	cleaned := *e
	cleaned.Kind = sanitizeText(e.Kind)
	cleaned.Message = sanitizeText(e.Message)
	return &cleaned
}
