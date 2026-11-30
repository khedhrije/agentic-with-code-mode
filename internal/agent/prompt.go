package agent

import (
	"strconv"
	"strings"

	"github.com/codemode/codemode/internal/domain"
)

// systemPrompt returns the persona prompt for the model. The business
// voice lives in the domain policy; the loop injects its real retry
// budget into the {attempts} placeholder.
func systemPrompt(p domain.Policy, maxCodeAttempts int) string {
	base := p.SystemPrompt
	if base == "" {
		base = domain.DefaultPolicy().SystemPrompt
	}
	if maxCodeAttempts <= 0 {
		maxCodeAttempts = 3
	}
	return strings.ReplaceAll(base, "{attempts}", strconv.Itoa(maxCodeAttempts))
}
