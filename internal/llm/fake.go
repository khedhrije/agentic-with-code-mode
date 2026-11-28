package llm

import (
	"context"
	"fmt"
	"strings"
	"sync"
)

// Fake is a scripted Client for tests. Each call to
// CreateChatCompletionStream pops the next scripted completion. Content is
// streamed word by word through onToken to exercise streaming consumers.
type Fake struct {
	mu    sync.Mutex
	Steps []Completion
	Calls []ChatRequest // recorded requests, in call order
	Err   error         // if set, returned by every call
}

// NewFake builds a fake client from scripted completions.
func NewFake(steps ...Completion) *Fake {
	return &Fake{Steps: steps}
}

// CreateChatCompletionStream implements Client.
func (f *Fake) CreateChatCompletionStream(_ context.Context, req ChatRequest, onToken func(delta string)) (*Completion, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Calls = append(f.Calls, req)
	if f.Err != nil {
		return nil, f.Err
	}
	if len(f.Steps) == 0 {
		return nil, fmt.Errorf("fake llm: no scripted completion left")
	}
	step := f.Steps[0]
	f.Steps = f.Steps[1:]

	if onToken != nil {
		for _, w := range strings.SplitAfter(step.Content, " ") {
			if w != "" {
				onToken(w)
			}
		}
	}
	out := step
	return &out, nil
}

// LastCall returns the most recent recorded request.
func (f *Fake) LastCall() ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.Calls) == 0 {
		return ChatRequest{}
	}
	return f.Calls[len(f.Calls)-1]
}

// RemainingSteps returns how many scripted completions are left.
func (f *Fake) RemainingSteps() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Steps)
}
