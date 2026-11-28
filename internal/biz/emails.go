package biz

import (
	"context"
	"fmt"
)

// SendEmail records a simulated outbound email (no real delivery).
func (s *Store) SendEmail(ctx context.Context, to, subject, body string) (*EmailSent, error) {
	if to == "" || subject == "" {
		return nil, fmt.Errorf("to and subject are required")
	}
	var e EmailSent
	err := s.DB.GetContext(ctx, &e, `
		INSERT INTO biz.emails_sent (to_addr, subject, body, sent_at)
		VALUES ($1, $2, $3, now())
		RETURNING id, to_addr, subject, body, sent_at`, to, subject, body)
	if err != nil {
		return nil, fmt.Errorf("send email: %w", err)
	}
	return &e, nil
}
