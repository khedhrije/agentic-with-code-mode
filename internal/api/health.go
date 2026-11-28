package api

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// HTTPPinger probes a GET URL. Used for the sandbox readiness check.
type HTTPPinger struct {
	url    string
	client *http.Client
}

// NewHTTPPinger builds a pinger with a short client timeout.
func NewHTTPPinger(url string) *HTTPPinger {
	return &HTTPPinger{
		url:    url,
		client: &http.Client{Timeout: 2 * time.Second},
	}
}

// Ping performs the GET request.
func (p *HTTPPinger) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.url, nil)
	if err != nil {
		return fmt.Errorf("build probe request: %w", err)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("probe %s: %w", p.url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("probe %s: status %d", p.url, resp.StatusCode)
	}
	return nil
}

// healthChecker aggregates readiness dependencies.
type healthChecker struct {
	mu    sync.RWMutex
	comps []component
}

type component struct {
	name string
	ping Pinger
}

func newHealthChecker() *healthChecker { return &healthChecker{} }

func (h *healthChecker) add(name string, p Pinger) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.comps = append(h.comps, component{name: name, ping: p})
}

// check pings every component concurrently and returns the failures.
func (h *healthChecker) check(ctx context.Context) []string {
	h.mu.RLock()
	comps := make([]component, len(h.comps))
	copy(comps, h.comps)
	h.mu.RUnlock()

	type result struct {
		name string
		err  error
	}
	results := make(chan result, len(comps))
	for _, c := range comps {
		go func(c component) {
			cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			results <- result{name: c.name, err: c.ping.Ping(cctx)}
		}(c)
	}

	var problems []string
	for range comps {
		r := <-results
		if r.err != nil {
			problems = append(problems, r.name+": "+r.err.Error())
		}
	}
	return problems
}
