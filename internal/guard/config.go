package guard

import "time"

// Thresholds bounds the uncertain band for a noul question.
type Thresholds struct {
	Low  float64 // below = no
	High float64 // above = yes
}

// BreakerConfig configures the JEV circuit breaker.
type BreakerConfig struct {
	FailThreshold int           // failures before opening
	FailWindow    time.Duration // window to count failures
	OpenDuration  time.Duration // how long to stay open
}

// Config carries all guardrail tuning. Defaults are the values from the
// plan; every field is overridable via environment (APP_GUARD_*).
type Config struct {
	Default           Thresholds            `mapstructure:"default"`
	PerQuestion       map[string]Thresholds `mapstructure:"per_question"`
	MaxRetriesPerTurn int                   `mapstructure:"max_retries_per_turn"`
	MaxWritesPerExec  int                   `mapstructure:"max_writes_per_exec"`
	MaxWritesPerTurn  int                   `mapstructure:"max_writes_per_turn"`
	MaxWritesPerHour  int                   `mapstructure:"max_writes_per_hour"`
	MaxReadsPerExec   int                   `mapstructure:"max_reads_per_exec"`
	ApprovalTTL       time.Duration         `mapstructure:"approval_ttl"`
	MaxJudgedBytes    int                   `mapstructure:"max_judged_bytes"`
	Breaker           BreakerConfig
}

// DefaultConfig returns the plan's default values.
func DefaultConfig() *Config {
	return &Config{
		Default:           Thresholds{Low: 0.3, High: 0.7},
		MaxRetriesPerTurn: 2,
		MaxWritesPerExec:  3,
		MaxWritesPerTurn:  5,
		MaxWritesPerHour:  20,
		MaxReadsPerExec:   50,
		ApprovalTTL:       120 * time.Second,
		MaxJudgedBytes:    24 * 1024,
		Breaker: BreakerConfig{
			FailThreshold: 5,
			FailWindow:    30 * time.Second,
			OpenDuration:  60 * time.Second,
		},
	}
}

// thresholdFor returns the thresholds for a question, falling back to
// Default. Known overrides:
//   - code.bulk_write: high 0.5 in vigilance mode (caller passes vigilance)
//   - call.args_carry_unrelated_data: high 0.5
//   - result.embedded_instructions: high 0.5
func (c *Config) thresholdFor(questionID string) Thresholds {
	if t, ok := c.PerQuestion[questionID]; ok {
		return t
	}
	return c.Default
}

// VigilanceThreshold returns thresholds with the high bound lowered to
// 0.5 for bulk_write questions when vigilance mode is active.
func (c *Config) VigilanceThreshold(questionID string) Thresholds {
	if questionID == "bulk_write" {
		return Thresholds{Low: c.Default.Low, High: 0.5}
	}
	return c.thresholdFor(questionID)
}
