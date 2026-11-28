package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// httpDispatcher forwards tool calls from the sandbox service to the api
// callback endpoint over HTTP. It is the only network path available to
// the sandbox container.
const (
	callbackRetryDelay = 100 * time.Millisecond
	callbackAttempts   = 3 // 1 try + 2 retries
	callbackBodyLimit  = 1 << 24
)

// callbackRequest is the RPC body the api expects on /internal/tool-call.
type callbackRequest struct {
	ExecutionID string          `json:"execution_id"`
	Seq         int64           `json:"seq"`
	Tool        string          `json:"tool"`
	Arguments   json.RawMessage `json:"arguments"`
}

// callbackResponse is the api's answer.
type callbackResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Bytes  int64           `json:"bytes"`
	Error  *struct {
		Kind    string `json:"kind"`
		Message string `json:"message"`
	} `json:"error"`
}

type httpDispatcher struct {
	callback    CallbackConfig
	executionID string
	client      *http.Client
	seq         atomic.Int64
}

var _ Dispatcher = (*httpDispatcher)(nil)

// NewHTTPDispatcher builds the dispatcher used by the sandbox service.
// The callback URL is already fully qualified (for example
// "http://api:8080/internal/tool-call") and the token is the one-shot
// execution token; neither is ever written to logs or errors.
func NewHTTPDispatcher(callback CallbackConfig, executionID string) Dispatcher {
	return &httpDispatcher{
		callback:    callback,
		executionID: executionID,
		client:      &http.Client{},
	}
}

// CallTool performs the RPC. Transport failures and 5xx answers are
// retried twice with a fixed backoff; anything else fails fast. The
// per-call timeout comes from the caller's context.
func (d *httpDispatcher) CallTool(ctx context.Context, jsName string, args json.RawMessage) (json.RawMessage, *ToolError) {
	if len(args) == 0 {
		args = json.RawMessage("null")
	}
	body, err := json.Marshal(callbackRequest{
		ExecutionID: d.executionID,
		Seq:         d.seq.Add(1),
		Tool:        jsName,
		Arguments:   args,
	})
	if err != nil {
		return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: fmt.Sprintf("encode callback request: %v", err)}
	}

	for attempt := 1; attempt <= callbackAttempts; attempt++ {
		if attempt > 1 {
			if err := waitBackoff(ctx); err != nil {
				return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: err.Error()}
			}
		}
		result, terr, retryable := d.attempt(ctx, jsName, body)
		if !retryable {
			return result, terr
		}
	}
	return nil, &ToolError{
		Tool:    jsName,
		Kind:    ToolErrKindRPC,
		Message: fmt.Sprintf("callback unreachable after %d attempts", callbackAttempts),
	}
}

func (d *httpDispatcher) attempt(ctx context.Context, jsName string, body []byte) (result json.RawMessage, terr *ToolError, retryable bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.callback.URL, bytes.NewReader(body))
	if err != nil {
		return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: fmt.Sprintf("build callback request: %v", err)}, false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.callback.Token)

	resp, err := d.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: ctx.Err().Error()}, false
		}
		return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: err.Error()}, true
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 500 {
		return nil, &ToolError{
			Tool:    jsName,
			Kind:    ToolErrKindRPC,
			Message: fmt.Sprintf("callback returned status %d", resp.StatusCode),
		}, true
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &ToolError{
			Tool:    jsName,
			Kind:    ToolErrKindRPC,
			Message: fmt.Sprintf("callback returned status %d", resp.StatusCode),
		}, false
	}

	var out callbackResponse
	dec := json.NewDecoder(io.LimitReader(resp.Body, callbackBodyLimit))
	if err := dec.Decode(&out); err != nil {
		return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: fmt.Sprintf("decode callback response: %v", err)}, true
	}
	if out.OK {
		return out.Result, nil, false
	}
	if out.Error == nil {
		return nil, &ToolError{Tool: jsName, Kind: ToolErrKindTool, Message: "callback reported failure without details"}, false
	}
	return nil, &ToolError{Tool: jsName, Kind: out.Error.Kind, Message: out.Error.Message}, false
}

func waitBackoff(ctx context.Context) error {
	select {
	case <-time.After(callbackRetryDelay):
		return nil
	case <-ctx.Done():
		return fmt.Errorf("callback retry cancelled: %w", ctx.Err())
	}
}
