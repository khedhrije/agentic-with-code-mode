package llm

import (
	"context"
	"sync"
	"time"
)

// ActiveModel is the resolved provider+model for one completion.
type ActiveModel struct {
	Provider  string
	BaseURL   string
	APIKey    string
	ModelID   string
	MaxTokens int
	// Prices per 1M tokens, off-peak base (USD).
	PriceInputHit  float64
	PriceInputMiss float64
	PriceOutput    float64
	// PeakMultiplier is applied to all prices during peak hours
	// (DeepSeek: peak = 2 × off-peak).
	PeakMultiplier float64
}

// Cost computes the completion cost from the token accounting and the
// peak window (Mon–Fri 01:00-04:00 and 06:00-10:00 UTC, holidays
// approximated out).
func (a ActiveModel) Cost(u Usage, at time.Time) float64 {
	if a.PriceInputHit == 0 && a.PriceInputMiss == 0 && a.PriceOutput == 0 {
		return 0
	}
	mult := 1.0
	if isPeak(at) && a.PeakMultiplier > 0 {
		mult = a.PeakMultiplier
	}
	hit := float64(u.CacheHitTokens) * a.PriceInputHit
	miss := float64(u.CacheMissTokens) * a.PriceInputMiss
	out := float64(u.CompletionTokens) * a.PriceOutput
	return (hit + miss + out) / 1_000_000 * mult
}

// isPeak reports whether t falls in a peak window: Monday to Friday,
// 01:00-04:00 and 06:00-10:00 UTC.
func isPeak(t time.Time) bool {
	t = t.UTC()
	wd := t.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	h := t.Hour()
	return (h >= 1 && h < 4) || (h >= 6 && h < 10)
}

// Resolver returns the current active model, or an error/empty value to
// fall back to the startup configuration.
type Resolver func(ctx context.Context) (ActiveModel, error)

// modelOverrideKey carries a per-turn model id through the context: the
// chat endpoint sets it when the user picked a model in the selector.
type modelOverrideKey struct{}

// WithModel records a per-turn model override in the context. The
// dynamic client (and its resolver) reads it with ModelFrom.
func WithModel(ctx context.Context, modelID string) context.Context {
	if modelID == "" {
		return ctx
	}
	return context.WithValue(ctx, modelOverrideKey{}, modelID)
}

// ModelFrom returns the per-turn model override, if any.
func ModelFrom(ctx context.Context) string {
	if v, ok := ctx.Value(modelOverrideKey{}).(string); ok {
		return v
	}
	return ""
}

// dynamicClient delegates each completion to a client built from the
// active provider+model, falling back to the startup client when the
// administration has no selection or the lookup fails. A short cache
// avoids one query per completion on busy turns.
type dynamicClient struct {
	fallback Client
	resolve  Resolver
	ttl      time.Duration

	mu           sync.Mutex
	cached       *realClient
	cachedActive *ActiveModel
	expiry       time.Time
}

// NewDynamicClient wraps a fallback client with an administration
// resolver. Passing nil resolver always uses the fallback.
func NewDynamicClient(fallback Client, resolve Resolver) Client {
	return &dynamicClient{fallback: fallback, resolve: resolve, ttl: 5 * time.Second}
}

func (d *dynamicClient) CreateChatCompletionStream(ctx context.Context, req ChatRequest, onToken func(delta string)) (*Completion, error) {
	client, active := d.current(ctx)
	completion, err := client.CreateChatCompletionStream(ctx, req, onToken)
	if err != nil {
		return nil, err
	}
	if active != nil {
		completion.Model = active.ModelID
		completion.CostUSD = active.Cost(completion.Usage, time.Now())
	}
	return completion, nil
}

func (d *dynamicClient) current(ctx context.Context) (Client, *ActiveModel) {
	if d.resolve == nil {
		return d.fallback, nil
	}
	d.mu.Lock()
	if d.cached != nil && time.Now().Before(d.expiry) {
		c, a := d.cached, d.cachedActive
		d.mu.Unlock()
		return c, a
	}
	d.mu.Unlock()

	active, err := d.resolve(ctx)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil || active.ModelID == "" || active.BaseURL == "" {
		// Fall back to startup config; retry the lookup after the TTL.
		d.expiry = time.Now().Add(d.ttl)
		return d.fallback, nil
	}
	rc := newRealClient(active.BaseURL, active.APIKey, active.ModelID, active.MaxTokens)
	d.cached = rc
	d.cachedActive = &active
	d.expiry = time.Now().Add(d.ttl)
	return rc, &active
}
