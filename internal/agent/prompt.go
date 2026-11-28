package agent

import "github.com/codemode/codemode/internal/domain"

// systemPrompt returns the persona prompt for the model. The business
// voice lives in the domain policy; the loop never hardcodes it.
func systemPrompt(p domain.Policy) string {
	if p.SystemPrompt == "" {
		return domain.DefaultPolicy().SystemPrompt
	}
	return p.SystemPrompt
}
