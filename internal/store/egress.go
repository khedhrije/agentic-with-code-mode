// Domaines externes approuvés pour l'outil http.request.

package store

import (
	"context"
)

// EgressDomainAllowed reports whether a domain is trusted for
// outbound http.request calls.
func (s *Store) EgressDomainAllowed(ctx context.Context, domain string) (bool, error) {
	var exists bool
	err := s.DB.GetContext(ctx, &exists,
		`SELECT EXISTS (SELECT 1 FROM app.egress_domains WHERE domain = $1)`, domain)
	if err != nil {
		return false, wrapDB("egress domain allowed", err)
	}
	return exists, nil
}

// TrustEgressDomain records an approved domain (idempotent).
func (s *Store) TrustEgressDomain(ctx context.Context, domain string) error {
	_, err := s.DB.ExecContext(ctx,
		`INSERT INTO app.egress_domains (domain) VALUES ($1)
		 ON CONFLICT (domain) DO NOTHING`, domain)
	if err != nil {
		return wrapDB("trust egress domain", err)
	}
	return nil
}
