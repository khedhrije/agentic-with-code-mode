package sandbox

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDispatcher is an in-memory Dispatcher with scriptable responses,
// concurrency tracking and optional latency.
type fakeDispatcher struct {
	mu          sync.Mutex
	respond     func(tool string, args json.RawMessage) (json.RawMessage, *ToolError)
	delay       time.Duration
	names       []string
	inFlight    int
	maxInFlight int
}

func (d *fakeDispatcher) CallTool(ctx context.Context, jsName string, args json.RawMessage) (json.RawMessage, *ToolError) {
	d.mu.Lock()
	d.names = append(d.names, jsName)
	d.inFlight++
	if d.inFlight > d.maxInFlight {
		d.maxInFlight = d.inFlight
	}
	respond, delay := d.respond, d.delay
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		d.inFlight--
		d.mu.Unlock()
	}()

	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return nil, &ToolError{Tool: jsName, Kind: ToolErrKindRPC, Message: ctx.Err().Error()}
		}
	}
	if respond != nil {
		return respond(jsName, args)
	}
	return json.RawMessage(`{}`), nil
}

func (d *fakeDispatcher) calls() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.names)
}

func (d *fakeDispatcher) maxConcurrent() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.maxInFlight
}

func testLimits() Limits {
	return Limits{
		WallClock:        3 * time.Second,
		Compute:          800 * time.Millisecond,
		MaxToolCalls:     50,
		MaxCodeBytes:     65536,
		MaxParallelCalls: 8,
		// The memory trip line is MaxDataBytes*4 process-wide; 16 MiB
		// keeps it (64 MiB) clear of allocation noise from other tests
		// running in parallel.
		MaxDataBytes: 16 << 20,
	}
}

func runCode(t *testing.T, ctx context.Context, engine Engine, code string, limits Limits, tools []string, dispatch Dispatcher, onLog func(LogLine)) *RunResult {
	t.Helper()
	if engine == nil {
		engine = NewLocalEngine()
	}
	if onLog == nil {
		onLog = func(LogLine) {}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := engine.Run(ctx, RunRequest{
		ExecutionID: "test-" + t.Name(),
		Code:        code,
		Tools:       tools,
		Limits:      limits,
	}, dispatch, onLog)
	if err != nil {
		t.Fatalf("Run returned an infrastructure error: %v", err)
	}
	return res
}

func assertErrorKind(t *testing.T, res *RunResult, kind string) *RunError {
	t.Helper()
	if res.OK {
		t.Fatalf("expected failure %q, got success (return %s)", kind, string(res.Return))
	}
	if res.Error == nil {
		t.Fatalf("expected error %q, got nil", kind)
	}
	if res.Error.Kind != kind {
		t.Fatalf("expected error kind %q, got %+v", kind, res.Error)
	}
	return res.Error
}

func assertReturn(t *testing.T, res *RunResult, want string) {
	t.Helper()
	if !res.OK {
		t.Fatalf("expected success, got error %+v", res.Error)
	}
	if string(res.Return) != want {
		t.Fatalf("return = %s, want %s", string(res.Return), want)
	}
}

// 1. Hermetic sandbox: no require, process, fetch, timers or XHR; unknown
// tool paths resolve to undefined and then throw naturally.
func TestSandboxIsHermetic(t *testing.T) {
	t.Parallel()
	code := `
var names = ["require", "process", "fetch", "setTimeout", "setInterval",
             "clearTimeout", "clearInterval", "setImmediate", "clearImmediate",
             "XMLHttpRequest", "Buffer", "global"];
var out = [];
for (var i = 0; i < names.length; i++) {
	out.push(names[i] + "=" + typeof globalThis[names[i]]);
}
out.push("sleep=" + typeof sleep);
out.push("console=" + typeof console);
out.push("ToolCallError=" + typeof ToolCallError);
return out.join("|");
`
	res := runCode(t, nil, nil, code, testLimits(), nil, &fakeDispatcher{}, nil)
	assertReturn(t, res, `"`+strings.Join([]string{
		"require=undefined", "process=undefined", "fetch=undefined",
		"setTimeout=undefined", "setInterval=undefined", "clearTimeout=undefined",
		"clearInterval=undefined", "setImmediate=undefined", "clearImmediate=undefined",
		"XMLHttpRequest=undefined", "Buffer=undefined", "global=undefined",
		"sleep=function", "console=object", "ToolCallError=function",
	}, "|")+`"`)

	res = runCode(t, nil, nil, `
var missing = tools.nimporte;
var kind = missing === undefined ? "undefined" : "present";
var threw = "no";
try { missing.quoi; } catch (e) { threw = e.name; }
return kind + "," + threw;
`, testLimits(), nil, &fakeDispatcher{}, nil)
	assertReturn(t, res, `"undefined,TypeError"`)
}

// 2. Infinite loop: the compute budget stops it, and try/catch cannot
// swallow the interrupt (it is uncatchable by design).
func TestInfiniteLoopComputeLimit(t *testing.T) {
	t.Parallel()
	limits := testLimits()
	limits.Compute = 500 * time.Millisecond
	limits.WallClock = 3 * time.Second

	start := time.Now()
	res := runCode(t, nil, nil, "while(true){}", limits, nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrComputeLimit)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("compute limit took %v, want < 2s", elapsed)
	}

	start = time.Now()
	res = runCode(t, nil, nil, "try { while(true){} } catch (e) { return 'caught'; }", limits, nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrComputeLimit)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("compute limit (try/catch variant) took %v, want < 2s", elapsed)
	}
}

// 3. Massive allocation: goja refuses the exponential string with a
// RangeError at its own allocation fence, which the engine reports as
// memory-limit; the process-wide trip line is the other path to the
// same kind. This test runs alone (no t.Parallel) because its
// allocations would trip the memory line of every concurrent run.
func TestMassiveAllocation(t *testing.T) {
	limits := testLimits()
	limits.Compute = 800 * time.Millisecond
	limits.WallClock = 5 * time.Second
	limits.MaxDataBytes = 64 * 1024 // trip line: 256 KiB of process allocation

	start := time.Now()
	res := runCode(t, nil, nil, `let s = "x"; while (true) { s = s + s; }`, limits, nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrMemoryLimit)
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("allocation limit took %v, want < 4s", elapsed)
	}
}

// 4. Wall clock: sleeps exhaust the wall clock while the compute budget
// stays intact (sleeping time is not compute).
func TestWallClockTimeout(t *testing.T) {
	t.Parallel()
	limits := testLimits()
	limits.WallClock = 300 * time.Millisecond
	limits.Compute = 5 * time.Second
	// Generous data budget so concurrent test allocation cannot trip the
	// process-wide memory line during this run.
	limits.MaxDataBytes = 64 << 20

	start := time.Now()
	res := runCode(t, nil, nil, `
await sleep(5000);
await sleep(5000);
await sleep(5000);
return "done";
`, limits, nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrTimeout)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("wall clock limit took %v, want < 2s", elapsed)
	}
}

// 5. Prototype pollution is confined to one run: a fresh runtime is
// built per Run, and pollution does not corrupt the tools tree.
func TestPrototypePollutionConfined(t *testing.T) {
	t.Parallel()
	engine := NewLocalEngine()
	tools := []string{"crm.echo"}
	dispatch := &fakeDispatcher{respond: func(tool string, _ json.RawMessage) (json.RawMessage, *ToolError) {
		return json.RawMessage(`{"v":42}`), nil
	}}

	res := runCode(t, nil, engine, `
Object.prototype.polluted = "x";
return ["polluted" in {}, typeof tools.crm.echo].join(",");
`, testLimits(), tools, dispatch, nil)
	assertReturn(t, res, `"true,function"`)

	res = runCode(t, nil, engine, `
var r = await tools.crm.echo({});
return ["polluted" in {}, typeof tools.crm.echo, r.v].join(",");
`, testLimits(), tools, dispatch, nil)
	assertReturn(t, res, `"false,function,42"`)
}

// 6. async/await and Promise.all: parallel calls return their results,
// and the MaxParallelCalls semaphore serializes them two at a time.
func TestParallelToolCallsAndSemaphore(t *testing.T) {
	t.Parallel()
	dispatch := &fakeDispatcher{
		delay: 60 * time.Millisecond,
		respond: func(_ string, args json.RawMessage) (json.RawMessage, *ToolError) {
			var in struct {
				I int `json:"i"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, &ToolError{Kind: ToolErrKindTool, Message: err.Error()}
			}
			return json.RawMessage(fmt.Sprintf(`{"v":%d}`, in.I)), nil
		},
	}
	limits := testLimits()
	limits.MaxParallelCalls = 2
	limits.WallClock = 5 * time.Second
	limits.Compute = 5 * time.Second

	res := runCode(t, nil, nil, `
var results = await Promise.all([
	tools.crm.echo({ i: 1 }),
	tools.crm.echo({ i: 2 }),
	tools.crm.echo({ i: 3 }),
]);
return results.map(function (r) { return r.v; }).join(",");
`, limits, []string{"crm.echo"}, dispatch, nil)
	assertReturn(t, res, `"1,2,3"`)

	if got := dispatch.maxConcurrent(); got != 2 {
		t.Fatalf("max concurrent tool calls = %d, want 2", got)
	}
	if got := dispatch.calls(); got != 3 {
		t.Fatalf("tool calls = %d, want 3", got)
	}
}

// 7. ToolCallError is catchable by the program and carries its kind.
func TestToolCallErrorCatchable(t *testing.T) {
	t.Parallel()
	dispatch := &fakeDispatcher{respond: func(tool string, _ json.RawMessage) (json.RawMessage, *ToolError) {
		return nil, &ToolError{Tool: tool, Kind: ToolErrKindTool, Message: "boom happened"}
	}}
	res := runCode(t, nil, nil, `
try {
	await tools.crm.boom({});
	return "no-throw";
} catch (e) {
	return e.kind + ":" + e.toolName + ":" + e.name;
}
`, testLimits(), []string{"crm.boom"}, dispatch, nil)
	assertReturn(t, res, `"tool-error:crm.boom:ToolCallError"`)
}

// 8. Error reporting with corrected line numbers, and tool failures in
// the error message.
func TestErrorLinesAndMessages(t *testing.T) {
	t.Parallel()

	// Syntax: line 1 of model code.
	res := runCode(t, nil, nil, "return x + ;", testLimits(), nil, &fakeDispatcher{}, nil)
	err := assertErrorKind(t, res, ErrSyntax)
	if err.Line < 1 {
		t.Fatalf("syntax error line = %d, want >= 1", err.Line)
	}

	// Runtime: undefinedFunction() sits on line 3 of model code; the
	// wrapper shifts everything by one line.
	res = runCode(t, nil, nil, "\n\nundefinedFunction();", testLimits(), nil, &fakeDispatcher{}, nil)
	err = assertErrorKind(t, res, ErrException)
	if err.Line != 3 {
		t.Fatalf("exception line = %d, want 3", err.Line)
	}

	// Uncaught tool rejection: exception with the tool in the message.
	dispatch := &fakeDispatcher{respond: func(tool string, _ json.RawMessage) (json.RawMessage, *ToolError) {
		return nil, &ToolError{Tool: tool, Kind: ToolErrKindTool, Message: "boom"}
	}}
	res = runCode(t, nil, nil, "return await tools.crm.fail({});", testLimits(), []string{"crm.fail"}, dispatch, nil)
	err = assertErrorKind(t, res, ErrException)
	if !strings.Contains(err.Message, "crm.fail") {
		t.Fatalf("exception message %q should mention the tool crm.fail", err.Message)
	}
	if !strings.Contains(err.Message, "boom") {
		t.Fatalf("exception message %q should carry the tool error", err.Message)
	}
}

// 9. Too many tool calls: rejected with a catchable ToolCallError, only
// the budgeted number of calls reaches the dispatcher.
func TestTooManyToolCalls(t *testing.T) {
	t.Parallel()
	limits := testLimits()
	limits.MaxToolCalls = 3
	dispatch := &fakeDispatcher{}

	res := runCode(t, nil, nil, `
var out = [];
for (var i = 0; i < 10; i++) {
	try {
		await tools.crm.echo({ i: i });
		out.push("ok");
	} catch (e) {
		out.push(e.kind);
	}
}
return out.join(",");
`, limits, []string{"crm.echo"}, dispatch, nil)
	assertReturn(t, res, `"ok,ok,ok,too-many-calls,too-many-calls,too-many-calls,too-many-calls,too-many-calls,too-many-calls,too-many-calls"`)

	if got := dispatch.calls(); got != 3 {
		t.Fatalf("dispatched tool calls = %d, want 3", got)
	}
	if got := res.Metrics.ToolCalls; got != 3 {
		t.Fatalf("metrics tool calls = %d, want 3", got)
	}
}

// 10. Data limit: cumulative tool results over the budget interrupt the
// run during the second call. Sequential: the low trip line
// (MaxDataBytes*4 = 6 MiB) is sensitive to concurrent test allocation.
func TestDataLimit(t *testing.T) {
	big := strings.Repeat("a", 1<<20)
	dispatch := &fakeDispatcher{respond: func(_ string, _ json.RawMessage) (json.RawMessage, *ToolError) {
		return json.RawMessage(`{"data":"` + big + `"}`), nil
	}}
	limits := testLimits()
	limits.MaxDataBytes = 3 << 19 // 1.5 MiB
	limits.WallClock = 5 * time.Second

	res := runCode(t, nil, nil, `
var a = await tools.crm.big({});
var b = await tools.crm.big({});
return "done";
`, limits, []string{"crm.big"}, dispatch, nil)
	assertErrorKind(t, res, ErrDataLimit)
}

// 11. invalid-return: functions and cyclic structures cannot be
// serialized.
func TestInvalidReturn(t *testing.T) {
	t.Parallel()
	res := runCode(t, nil, nil, `return function(){};`, testLimits(), nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrInvalidReturn)

	res = runCode(t, nil, nil, `var a = {}; a.self = a; return a;`, testLimits(), nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrInvalidReturn)
}

// 12. sleep is capped at 5 seconds: sleep(60000) does not block the run
// beyond the cap.
func TestSleepCapped(t *testing.T) {
	t.Parallel()
	limits := testLimits()
	limits.WallClock = 8 * time.Second
	limits.Compute = 8 * time.Second
	// The run sleeps for ~5s while the whole parallel batch allocates;
	// keep the memory trip line out of reach.
	limits.MaxDataBytes = 256 << 20

	start := time.Now()
	res := runCode(t, nil, nil, `
var t0 = Date.now();
await sleep(60000);
return Date.now() - t0;
`, limits, nil, &fakeDispatcher{}, nil)
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("sleep(60000) took %v, want < 6s", elapsed)
	}
	if !res.OK {
		t.Fatalf("expected success, got error %+v", res.Error)
	}
	var ms float64
	if err := json.Unmarshal(res.Return, &ms); err != nil {
		t.Fatalf("decode return: %v", err)
	}
	if ms < 4500 || ms > 5800 {
		t.Fatalf("measured sleep = %vms, want between 4500 and 5800", ms)
	}
}

// 13. Logs stream in order through onLog and land in RunResult.Logs.
func TestLogStreaming(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var got []LogLine
	onLog := func(l LogLine) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, l)
	}
	res := runCode(t, nil, nil, `
console.log("one");
console.warn("two", 2);
console.error("three");
return "ok";
`, testLimits(), nil, &fakeDispatcher{}, onLog)
	assertReturn(t, res, `"ok"`)

	mu.Lock()
	defer mu.Unlock()
	want := []LogLine{
		{Level: "log", Text: "one"},
		{Level: "warn", Text: "two 2"},
		{Level: "error", Text: "three"},
	}
	if len(got) != len(want) {
		t.Fatalf("onLog calls = %d (%v), want %d", len(got), got, len(want))
	}
	for i, l := range want {
		if got[i] != l {
			t.Fatalf("onLog[%d] = %+v, want %+v", i, got[i], l)
		}
	}
	if len(res.Logs) != len(want) {
		t.Fatalf("result logs = %d, want %d", len(res.Logs), len(want))
	}
	for i, l := range want {
		if res.Logs[i] != l {
			t.Fatalf("res.Logs[%d] = %+v, want %+v", i, res.Logs[i], l)
		}
	}
}

// 14. A cancelled context aborts the run quickly.
func TestContextCancelled(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	limits := testLimits()
	limits.WallClock = 10 * time.Second
	limits.Compute = 10 * time.Second

	start := time.Now()
	res := runCode(t, ctx, nil, `await sleep(5000); return "never";`, limits, nil, &fakeDispatcher{}, nil)
	assertErrorKind(t, res, ErrAborted)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("abort took %v, want < 1s", elapsed)
	}
}

// Bonus: log output limit. More than 2000 console lines interrupt the
// run and the collected logs stay capped.
func TestLogOutputLimit(t *testing.T) {
	t.Parallel()
	var forwarded int
	res := runCode(t, nil, nil, `
for (var i = 0; i < 5000; i++) { console.log("line " + i); }
return "done";
`, testLimits(), nil, &fakeDispatcher{}, func(LogLine) { forwarded++ })
	assertErrorKind(t, res, ErrOutputLimit)
	if len(res.Logs) > maxLogLines {
		t.Fatalf("collected logs = %d, want <= %d", len(res.Logs), maxLogLines)
	}
	if forwarded > maxLogLines {
		t.Fatalf("forwarded logs = %d, want <= %d", forwarded, maxLogLines)
	}
}

// 15. Simple return and coherent metrics.
func TestSimpleReturnAndMetrics(t *testing.T) {
	t.Parallel()
	res := runCode(t, nil, nil, `return 1 + 2;`, testLimits(), nil, &fakeDispatcher{}, nil)
	assertReturn(t, res, `3`)
	if res.Error != nil {
		t.Fatalf("unexpected error %+v", res.Error)
	}
	if res.Metrics.ToolCalls != 0 {
		t.Fatalf("tool calls = %d, want 0", res.Metrics.ToolCalls)
	}
	if res.Metrics.DurationMS < 0 || res.Metrics.ComputeMS < 0 {
		t.Fatalf("negative metrics %+v", res.Metrics)
	}
	if res.Metrics.DataInBytes != 0 || res.Metrics.DataOutBytes != int64(len(res.Return)) {
		t.Fatalf("data metrics = %+v, want in=0 out=%d", res.Metrics, len(res.Return))
	}
}
