package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"
	"github.com/dop251/goja/parser"
	"github.com/dop251/goja_nodejs/eventloop"
)

// Execution knobs. The watchdog samples budgets every 50 ms; sleep is
// capped so a suspended program still hits the wall clock; tool calls get
// a per-call timeout independent of the program budget.
const (
	watchInterval              = 50 * time.Millisecond
	maxSleep                   = 5 * time.Second
	toolCallTimeout            = 60 * time.Second
	interruptGrace             = 1 * time.Second // interrupt -> hard loop termination
	interruptResultWait        = 300 * time.Millisecond
	maxLogLines                = 2000
	maxLogBytes         int64  = 200 * 1024
	memFactor           uint64 = 4 // MaxDataBytes * memFactor = allocation trip line
)

// The model code is wrapped in an async IIFE so top-level return is legal
// and the result is always a promise. Every reported line number is
// corrected by one line because of this prefix.
const (
	programPrefix = "(async () => {\n"
	programSuffix = "\n})()"
	programName   = "program"
)

// blockedGlobals are installed by the event loop constructor (timers,
// require) and must not be reachable from model code. The only way to
// wait is sleep(ms); the only way to reach the outside is tools.*.
var blockedGlobals = []string{
	"require",
	"setTimeout",
	"setInterval",
	"clearTimeout",
	"clearInterval",
	"setImmediate",
	"clearImmediate",
}

// setupScript installs the JS half of the sandbox globals: the console
// shim (captured through the __emitLog Go native) and the ToolCallError
// class. __toolCallError is a plain factory so Go can build rejection
// values with a normal call (class constructors need "new").
const setupScript = `
globalThis.console = {
	log:   function() { __emitLog("log",   __formatLogArgs(arguments)); },
	info:  function() { __emitLog("info",  __formatLogArgs(arguments)); },
	warn:  function() { __emitLog("warn",  __formatLogArgs(arguments)); },
	error: function() { __emitLog("error", __formatLogArgs(arguments)); },
	debug: function() { __emitLog("debug", __formatLogArgs(arguments)); }
};
function __formatLogArgs(args) {
	var parts = [];
	for (var i = 0; i < args.length; i++) {
		var v = args[i];
		var s;
		if (typeof v === "string") { s = v; }
		else if (v === null) { s = "null"; }
		else if (v === undefined) { s = "undefined"; }
		else {
			try {
				s = JSON.stringify(v);
				if (s === undefined) { s = String(v); }
			} catch (e) { s = String(v); }
		}
		parts.push(s);
	}
	return parts.join(" ");
}
class ToolCallError extends Error {
	constructor(toolName, kind, message) {
		super(message);
		this.name = "ToolCallError";
		this.toolName = toolName;
		this.kind = kind;
	}
}
globalThis.ToolCallError = ToolCallError;
globalThis.__toolCallError = function(toolName, kind, message) {
	return new ToolCallError(toolName, kind, message);
};
`

// stackFrameRe extracts "at <src>:<line>:<col>" from an error .stack.
var stackFrameRe = regexp.MustCompile(`(?m)^\s*at .*?:(\d+):\d+`)

// syntaxLineRe extracts the line from a parser error message fallback.
var syntaxLineRe = regexp.MustCompile(`Line (\d+):`)

// totalAllocSamples process-wide allocation counters. ReadMemStats does a
// short stop-the-world; sampling it every 50 ms is the accepted cost of
// the best-effort memory trip line.
func totalAllocNow() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.TotalAlloc
}

// localEngine executes programs with goja, one fresh runtime per Run.
type localEngine struct{}

// NewLocalEngine returns an Engine running programs in-process. State is
// never shared between runs: every Run builds a new event loop and a new
// goja runtime, so prototype pollution and global mutation cannot leak
// from one program to the next.
func NewLocalEngine() Engine { return localEngine{} }

var _ Engine = localEngine{}

// failureInfo is a rejection reason normalized on the event loop.
type failureInfo struct {
	Name     string // JS error name ("TypeError", "RangeError", "ToolCallError")
	Message  string
	Stack    string
	Kind     string // ToolCallError kind, empty for plain JS errors
	ToolName string
}

// outcome is the terminal state of a program as observed by Run.
type outcome struct {
	kind    string      // "" = fulfilled, otherwise an Err* kind
	message string      // detail for synthetic outcomes
	value   interface{} // Export() of the fulfilled return value
	failure failureInfo // normalized rejection (kind == ErrException)
}

// runState carries everything one execution needs. Fields are accessed
// from three kinds of goroutines: the Run goroutine (budgets, results),
// the event loop goroutine (all goja values) and per-tool-call dispatch
// goroutines (atomics only). The comments on each field say who owns it.
type runState struct {
	req      RunRequest
	dispatch Dispatcher
	onLog    func(LogLine)
	loop     *eventloop.EventLoop

	// ctx is the cancellable context derived from the Run context; read
	// by dispatch goroutines.
	ctx context.Context

	// vm is the loop's runtime; guarded by vmMu because the watchdog
	// interrupts it from the Run goroutine.
	vmMu sync.Mutex
	vm   *goja.Runtime

	// toolErrFactory builds ToolCallError rejection values; only touched
	// on the loop goroutine (set at setup, used by call settling).
	toolErrFactory goja.Callable

	start   time.Time
	sem     chan struct{} // MaxParallelCalls slots
	memBase uint64        // runtime.TotalAlloc at run start (Run goroutine)

	// Atomics, shared across goroutines.
	attempts    atomic.Int64 // call attempts (budget-checked before dispatch)
	toolCalls   atomic.Int64 // calls that reached the dispatcher
	dataInBytes atomic.Int64
	inFlight    atomic.Int64 // tool calls in flight (compute exclusion)
	sleeping    atomic.Int64 // pending sleep timers (compute exclusion)

	// Logs, guarded by logsMu.
	logsMu    sync.Mutex
	logs      []LogLine
	logsBytes int64
	logsOver  bool

	// Interrupt state. kind is set once, before vm.Interrupt.
	kindMu         sync.Mutex
	kind           string
	interruptOnce  sync.Once
	interruptFired chan struct{}
	terminateOnce  sync.Once

	// Outcome plumbing; sendOutcome is non-blocking.
	outcomeCh chan outcome

	// waiting accumulates sampled idle time; owned by the Run goroutine.
	waiting time.Duration
}

func (localEngine) Run(ctx context.Context, req RunRequest, dispatch Dispatcher, onLog func(LogLine)) (*RunResult, error) {
	if dispatch == nil {
		return nil, errors.New("sandbox: dispatcher must not be nil")
	}
	if onLog == nil {
		onLog = func(LogLine) {}
	}

	start := time.Now()

	// Compile outside the loop: parsing is pure and lets syntax errors
	// return without ever starting the engine.
	prg, err := goja.Compile(programName, programPrefix+req.Code+programSuffix, false)
	if err != nil {
		return syntaxResult(err, start), nil
	}

	loop := eventloop.NewEventLoop(eventloop.EnableConsole(false))
	loop.Start()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	st := &runState{
		req:            req,
		dispatch:       dispatch,
		onLog:          onLog,
		loop:           loop,
		ctx:            runCtx,
		start:          start,
		sem:            make(chan struct{}, parallelSlots(req.Limits.MaxParallelCalls)),
		interruptFired: make(chan struct{}),
		outcomeCh:      make(chan outcome, 1),
		memBase:        totalAllocNow(),
	}
	defer st.shutdown()

	if !loop.RunOnLoop(func(vm *goja.Runtime) { st.setupAndRun(vm, prg) }) {
		return nil, errors.New("sandbox: event loop terminated before the program could start")
	}

	return st.await(runCtx), nil
}

func parallelSlots(n int) int {
	if n < 1 {
		return 1
	}
	return n
}

// shutdown releases the run context and stops the loop. On the normal
// path the loop is idle and Terminate is synchronous and cheap; after an
// interrupt the loop goroutine may be stuck mid-job, so termination is
// asynchronous and best effort (the interrupt grace timer also lands
// here, idempotently).
func (st *runState) shutdown() {
	st.terminateOnce.Do(func() {
		if st.getKind() != "" {
			go st.loop.Terminate()
		} else {
			st.loop.Terminate()
		}
	})
}

// await watches budgets and contexts until the program reports an
// outcome or an interrupt is confirmed.
func (st *runState) await(ctx context.Context) *RunResult {
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()

	done := ctx.Done()
	interruptFired := st.interruptFired
	var graceDeadline <-chan time.Time

	for {
		select {
		case out := <-st.outcomeCh:
			return st.resultFromOutcome(out)
		case <-done:
			done = nil
			st.interrupt(ErrAborted)
		case <-interruptFired:
			interruptFired = nil
			graceDeadline = time.After(interruptResultWait)
		case <-ticker.C:
			if kind := st.checkLimits(); kind != "" {
				st.interrupt(kind)
			}
		case <-graceDeadline:
			return st.resultInterrupted()
		}
	}
}

// checkLimits samples the budgets. Time with a tool call in flight or a
// pending sleep does not count against the compute budget. The memory
// check is a best-effort process-wide allocation trip line
// (TotalAlloc delta), documented as such: the container limit is the
// real boundary.
func (st *runState) checkLimits() string {
	wall := time.Since(st.start)
	if st.inFlight.Load() > 0 || st.sleeping.Load() > 0 {
		st.waiting += watchInterval
	}
	if wall > st.req.Limits.WallClock {
		return ErrTimeout
	}
	if wall-st.waiting > st.req.Limits.Compute {
		return ErrComputeLimit
	}
	if st.req.Limits.MaxDataBytes > 0 {
		if totalAllocNow()-st.memBase > uint64(st.req.Limits.MaxDataBytes)*memFactor {
			return ErrMemoryLimit
		}
	}
	return ""
}

// interrupt marks the failure, pokes the runtime and schedules the hard
// termination. Idempotent: the first kind wins.
func (st *runState) interrupt(kind string) {
	st.kindMu.Lock()
	if st.kind != "" {
		st.kindMu.Unlock()
		return
	}
	st.kind = kind
	st.kindMu.Unlock()

	st.interruptOnce.Do(func() { close(st.interruptFired) })

	st.vmMu.Lock()
	vm := st.vm
	st.vmMu.Unlock()
	if vm != nil {
		vm.Interrupt(kind)
	}

	time.AfterFunc(interruptGrace, func() { st.terminateOnce.Do(func() { go st.loop.Terminate() }) })
}

func (st *runState) getKind() string {
	st.kindMu.Lock()
	defer st.kindMu.Unlock()
	return st.kind
}

// setupAndRun runs on the event loop goroutine: it installs globals,
// runs the program and attaches the result handlers.
func (st *runState) setupAndRun(vm *goja.Runtime, prg *goja.Program) {
	st.vmMu.Lock()
	st.vm = vm
	st.vmMu.Unlock()

	// Last-resort net: a Go-level panic here would kill the loop
	// goroutine and the whole process. Convert it into a run error.
	defer func() {
		if r := recover(); r != nil {
			st.sendOutcome(outcome{kind: ErrException, message: fmt.Sprintf("internal execution error: %v", r)})
		}
	}()

	if err := st.setupGlobals(vm); err != nil {
		st.sendOutcome(outcome{kind: ErrException, message: fmt.Sprintf("engine setup failed: %v", err)})
		return
	}

	// An interrupt may have fired before the program started.
	if kind := st.getKind(); kind != "" {
		st.sendOutcome(outcome{kind: kind})
		return
	}

	p, err := vm.RunProgram(prg)
	if err != nil {
		st.reportProgramError(vm, err)
		return
	}
	st.attachHandlers(vm, p)
}

func (st *runState) setupGlobals(vm *goja.Runtime) error {
	// Go natives first, the setup script references them.
	if err := vm.Set("__emitLog", func(call goja.FunctionCall) goja.Value {
		st.emitLog(call.Argument(0).String(), call.Argument(1).String())
		return goja.Undefined()
	}); err != nil {
		return fmt.Errorf("set __emitLog: %w", err)
	}
	if err := vm.Set("sleep", func(call goja.FunctionCall) goja.Value {
		return st.sleep(vm, call.Argument(0).ToInteger())
	}); err != nil {
		return fmt.Errorf("set sleep: %w", err)
	}
	if err := vm.Set("tools", buildToolsTree(vm, st)); err != nil {
		return fmt.Errorf("set tools: %w", err)
	}

	if _, err := vm.RunString(setupScript); err != nil {
		return fmt.Errorf("run setup script: %w", err)
	}
	factory, ok := goja.AssertFunction(vm.GlobalObject().Get("__toolCallError"))
	if !ok {
		return errors.New("ToolCallError factory is missing after setup")
	}
	st.toolErrFactory = factory

	// Strip the globals the event loop constructor installed: no timers,
	// no require. sleep(ms) is the only way to wait.
	for _, name := range blockedGlobals {
		if err := vm.GlobalObject().Delete(name); err != nil {
			return fmt.Errorf("delete global %s: %w", name, err)
		}
	}
	return nil
}

// buildToolsTree turns "crm.list_orders" into tools.crm.list_orders
// functions. Intermediate segments become plain objects; unknown names
// stay undefined so a typo raises a natural TypeError.
func buildToolsTree(vm *goja.Runtime, st *runState) *goja.Object {
	root := vm.NewObject()
	for _, name := range st.req.Tools {
		parts := strings.Split(name, ".")
		if !validToolPath(parts) {
			continue
		}
		obj := root
		for _, part := range parts[:len(parts)-1] {
			var next *goja.Object
			if v := obj.Get(part); v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
				if o, isObj := v.(*goja.Object); isObj {
					next = o
				}
			}
			if next == nil {
				next = vm.NewObject()
				if err := obj.Set(part, next); err != nil {
					continue
				}
			}
			obj = next
		}
		_ = obj.Set(parts[len(parts)-1], st.toolFunction(vm, name))
	}
	return root
}

// validToolPath rejects empty segments and prototype-chain escape hatches
// (__proto__, constructor) that would let a tool definition write onto
// shared prototypes.
func validToolPath(parts []string) bool {
	if len(parts) == 0 {
		return false
	}
	for _, p := range parts {
		switch p {
		case "", "__proto__", "constructor", "prototype":
			return false
		}
	}
	return true
}

func (st *runState) toolFunction(vm *goja.Runtime, jsName string) goja.Value {
	return vm.ToValue(func(call goja.FunctionCall) goja.Value {
		return st.startToolCall(vm, jsName, call)
	})
}

// startToolCall runs on the loop goroutine. It returns a promise that is
// settled on the loop once the dispatcher answers.
func (st *runState) startToolCall(vm *goja.Runtime, jsName string, call goja.FunctionCall) goja.Value {
	p, resolve, reject := vm.NewPromise()

	// Budget first: over-limit calls reject with a catchable
	// ToolCallError instead of dispatching.
	if st.attempts.Add(1) > int64(st.req.Limits.MaxToolCalls) {
		st.rejectTool(vm, reject, jsName, ErrTooManyCalls,
			fmt.Sprintf("tool call budget exceeded (max %d)", st.req.Limits.MaxToolCalls))
		return vm.ToValue(p)
	}

	args, err := marshalArguments(call)
	if err != nil {
		// A TypeError thrown from the native function is caught by the
		// interpreter and surfaces to the program as a normal exception.
		panic(vm.NewTypeError("tool %s: %v", jsName, err))
	}

	st.inFlight.Add(1)
	go func() {
		defer st.inFlight.Add(-1)

		// Serialize dispatches through the parallelism semaphore.
		select {
		case st.sem <- struct{}{}:
		case <-st.ctx.Done():
			st.settleOnLoop(func(vm *goja.Runtime) {
				st.rejectTool(vm, reject, jsName, ToolErrKindRPC, "execution cancelled before dispatch")
			})
			return
		}
		defer func() { <-st.sem }()

		callBudget := toolCallTimeout
		if st.req.Limits.ToolCallTimeout > 0 {
			callBudget = st.req.Limits.ToolCallTimeout
		}
		callCtx, cancel := context.WithTimeout(st.ctx, callBudget)
		defer cancel()

		st.toolCalls.Add(1)
		result, terr := st.dispatch.CallTool(callCtx, jsName, args)

		if terr != nil {
			tool, kind, message := terr.Tool, terr.Kind, terr.Message
			st.settleOnLoop(func(vm *goja.Runtime) {
				st.rejectTool(vm, reject, tool, kind, message)
			})
			return
		}

		// Cumulative received-data budget. Exceeding it both rejects the
		// promise (so an awaiting program unwinds) and interrupts the run
		// (the failure is not catchable).
		if n := st.dataInBytes.Add(int64(len(result))); st.req.Limits.MaxDataBytes > 0 && n > st.req.Limits.MaxDataBytes {
			st.settleOnLoop(func(vm *goja.Runtime) {
				st.rejectTool(vm, reject, jsName, ErrDataLimit, "tool data budget exceeded")
			})
			st.interrupt(ErrDataLimit)
			return
		}

		var value interface{}
		if err := json.Unmarshal(result, &value); err != nil {
			st.settleOnLoop(func(vm *goja.Runtime) {
				st.rejectTool(vm, reject, jsName, ToolErrKindTool, "tool result is not valid JSON: "+err.Error())
			})
			return
		}
		st.settleOnLoop(func(vm *goja.Runtime) {
			_ = resolve(value)
		})
	}()

	return vm.ToValue(p)
}

// settleOnLoop schedules promise settling on the event loop; after the
// run is over the loop is terminated and the call is silently dropped.
func (st *runState) settleOnLoop(fn func(vm *goja.Runtime)) {
	st.loop.RunOnLoop(fn)
}

// rejectTool rejects with a ToolCallError instance built on the loop.
func (st *runState) rejectTool(vm *goja.Runtime, reject func(interface{}) error, tool, kind, message string) {
	if st.toolErrFactory != nil {
		if v, err := st.toolErrFactory(nil, vm.ToValue(tool), vm.ToValue(kind), vm.ToValue(message)); err == nil {
			_ = reject(v)
			return
		}
	}
	// Factory unavailable (should not happen): a plain object with the
	// same properties still reads correctly in catch handlers.
	_ = reject(map[string]interface{}{"toolName": tool, "kind": kind, "message": message})
}

// marshalArguments converts the call arguments to JSON: none -> null,
// one -> that value, more -> an error.
func marshalArguments(call goja.FunctionCall) (json.RawMessage, error) {
	switch len(call.Arguments) {
	case 0:
		return json.RawMessage("null"), nil
	case 1:
		data, err := json.Marshal(call.Argument(0).Export())
		if err != nil {
			return nil, fmt.Errorf("arguments are not JSON-serializable: %w", err)
		}
		return data, nil
	default:
		return nil, errors.New("pass a single arguments object")
	}
}

// sleep returns a promise resolved off the JS thread after min(ms, 5s).
// While a sleep is pending the compute budget does not tick down, but
// the wall clock does.
func (st *runState) sleep(vm *goja.Runtime, ms int64) goja.Value {
	if ms < 0 {
		ms = 0
	}
	if ms > maxSleep.Milliseconds() {
		ms = maxSleep.Milliseconds()
	}
	p, resolve, _ := vm.NewPromise()
	st.sleeping.Add(1)
	st.loop.SetTimeout(func(*goja.Runtime) {
		st.sleeping.Add(-1)
		// The only error is a late interrupt after the loop moved on.
		_ = resolve(nil)
	}, time.Duration(ms)*time.Millisecond)
	return vm.ToValue(p)
}

// emitLog records a console line, enforces the output cap and forwards
// to onLog. Runs on the loop goroutine.
func (st *runState) emitLog(level, text string) {
	st.logsMu.Lock()
	if !st.logsOver {
		if len(st.logs) >= maxLogLines || st.logsBytes+int64(len(text)) > maxLogBytes {
			st.logsOver = true
		} else {
			st.logs = append(st.logs, LogLine{Level: level, Text: text})
			st.logsBytes += int64(len(text))
		}
	}
	st.logsMu.Unlock()

	if st.logsOver {
		// Too much output is an uncatchable run failure.
		st.interrupt(ErrOutputLimit)
		return
	}
	st.onLog(LogLine{Level: level, Text: text})
}

// attachHandlers wires the program promise to Go handlers so the outcome
// (fulfilled value or normalized rejection) crosses to Run while still
// on the loop.
func (st *runState) attachHandlers(vm *goja.Runtime, p goja.Value) {
	thenHandler := vm.ToValue(func(call goja.FunctionCall) goja.Value {
		var exported interface{}
		if ex := vm.Try(func() { exported = call.Argument(0).Export() }); ex != nil {
			st.sendOutcome(outcome{kind: ErrInvalidReturn, message: "return value could not be converted: " + ex.String()})
			return goja.Undefined()
		}
		st.sendOutcome(outcome{value: exported})
		return goja.Undefined()
	})
	catchHandler := vm.ToValue(func(call goja.FunctionCall) goja.Value {
		st.sendOutcome(outcome{kind: ErrException, failure: normalizeRejection(vm, call.Argument(0))})
		return goja.Undefined()
	})

	pObj := p.ToObject(vm)
	var then goja.Callable
	isCallable := false
	if ex := vm.Try(func() { then, isCallable = goja.AssertFunction(pObj.Get("then")) }); ex != nil || !isCallable {
		// The wrapper always yields a promise; this is pure defense.
		var exported interface{}
		if ex != nil {
			st.sendOutcome(outcome{kind: ErrInvalidReturn, message: "return value could not be read: " + ex.String()})
			return
		}
		if ex := vm.Try(func() { exported = p.Export() }); ex != nil {
			st.sendOutcome(outcome{kind: ErrInvalidReturn, message: "return value could not be converted: " + ex.String()})
			return
		}
		st.sendOutcome(outcome{value: exported})
		return
	}
	// then() must be invoked with the promise itself as "this".
	if _, err := then(pObj, thenHandler, catchHandler); err != nil {
		st.reportProgramError(vm, err)
	}
}

// reportProgramError maps a RunProgram error to an outcome. Interrupts
// are uncatchable in JS and carry the failure kind as their reason.
func (st *runState) reportProgramError(vm *goja.Runtime, err error) {
	var interrupted *goja.InterruptedError
	if errors.As(err, &interrupted) {
		kind := st.getKind()
		if kind == "" {
			kind = fmt.Sprint(interrupted.Value())
		}
		st.sendOutcome(outcome{kind: kind})
		return
	}
	var ex *goja.Exception
	if errors.As(err, &ex) {
		st.sendOutcome(outcome{kind: ErrException, failure: exceptionFailure(vm, ex)})
		return
	}
	st.sendOutcome(outcome{kind: ErrException, message: err.Error()})
}

// exceptionFailure normalizes a goja exception value.
func exceptionFailure(vm *goja.Runtime, ex *goja.Exception) failureInfo {
	return normalizeRejection(vm, ex.Value())
}

// normalizeRejection extracts message, name, stack and ToolCallError
// fields from a rejection reason, on the loop.
func normalizeRejection(vm *goja.Runtime, reason goja.Value) failureInfo {
	var f failureInfo
	if obj, isObj := reason.(*goja.Object); isObj {
		f.Name = propString(vm, obj, "name")
		f.Message = propString(vm, obj, "message")
		f.Stack = propString(vm, obj, "stack")
		f.Kind = propString(vm, obj, "kind")
		f.ToolName = propString(vm, obj, "toolName")
		if f.Message == "" {
			f.Message = valueString(vm, reason)
		}
		return f
	}
	f.Message = valueString(vm, reason)
	return f
}

func propString(vm *goja.Runtime, obj *goja.Object, name string) string {
	var out string
	if ex := vm.Try(func() {
		v := obj.Get(name)
		if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
			return
		}
		if s, ok := v.Export().(string); ok {
			out = s
		} else {
			out = v.String()
		}
	}); ex != nil {
		return "" // a throwing getter: ignore the property
	}
	return out
}

func valueString(vm *goja.Runtime, v goja.Value) string {
	var out string
	if ex := vm.Try(func() { out = v.String() }); ex != nil {
		return "<unstringifiable>"
	}
	return out
}

func (st *runState) sendOutcome(o outcome) {
	select {
	case st.outcomeCh <- o:
	default: // first terminal signal wins
	}
}

// resultFromOutcome builds the final RunResult. An interrupt decided
// before the outcome wins: limits are hard failures even if the program
// happened to finish anyway.
func (st *runState) resultFromOutcome(out outcome) *RunResult {
	res := &RunResult{Logs: st.snapshotLogs()}
	res.Metrics = st.metrics()

	if kind := st.getKind(); kind != "" {
		res.Error = &RunError{Kind: kind, Message: kindMessage(kind)}
		return res
	}

	switch {
	case out.kind == "":
		data, err := json.Marshal(out.value)
		if err != nil {
			res.Error = &RunError{
				Kind:    ErrInvalidReturn,
				Message: "return value is not JSON-serializable: " + err.Error(),
			}
			return res
		}
		res.OK = true
		res.Return = data
		res.Metrics.DataOutBytes = int64(len(data)) + res.Metrics.LogsBytes
	case out.kind == ErrException && out.failure.Message != "":
		res.Error = &RunError{
			Kind:    exceptionKind(out.failure),
			Message: exceptionMessage(out.failure),
			Line:    lineFromStack(out.failure.Stack),
		}
	case out.failure.Message != "" || out.failure.ToolName != "":
		res.Error = &RunError{
			Kind:    exceptionKind(out.failure),
			Message: exceptionMessage(out.failure),
			Line:    lineFromStack(out.failure.Stack),
		}
	default:
		res.Error = &RunError{Kind: out.kind, Message: kindMessage(out.kind)}
		if res.Error.Message == out.kind { // unknown kind: keep any detail
			res.Error.Message = firstNonEmpty(out.message, out.kind)
		}
	}
	return res
}

// resultInterrupted fabricates the result when the program did not
// unwind within the grace window after an interrupt.
func (st *runState) resultInterrupted() *RunResult {
	res := &RunResult{Logs: st.snapshotLogs()}
	res.Metrics = st.metrics()
	kind := st.getKind()
	if kind == "" {
		kind = ErrTimeout
	}
	res.Error = &RunError{Kind: kind, Message: kindMessage(kind)}
	return res
}

func (st *runState) snapshotLogs() []LogLine {
	st.logsMu.Lock()
	defer st.logsMu.Unlock()
	if len(st.logs) == 0 {
		return nil
	}
	logs := make([]LogLine, len(st.logs))
	copy(logs, st.logs)
	return logs
}

func (st *runState) metrics() Metrics {
	st.logsMu.Lock()
	logsBytes := st.logsBytes
	st.logsMu.Unlock()

	wall := time.Since(st.start)
	return Metrics{
		DurationMS:  wall.Milliseconds(),
		ComputeMS:   (wall - st.waiting).Milliseconds(),
		ToolCalls:   st.toolCalls.Load(),
		DataInBytes: st.dataInBytes.Load(),
		LogsBytes:   logsBytes,
	}
}

// exceptionKind maps a normalized failure to the reported kind. goja
// refuses oversized string and array allocations with a RangeError
// ("Invalid array or string length"); that failure is the allocation
// fence, so it is reported as the memory limit rather than a generic
// exception.
func exceptionKind(f failureInfo) string {
	if f.Name == "RangeError" && strings.HasPrefix(f.Message, "Invalid array or string length") {
		return ErrMemoryLimit
	}
	return ErrException
}

func exceptionMessage(f failureInfo) string {
	switch {
	case f.ToolName != "" && f.Kind != "":
		return fmt.Sprintf("tool %s failed (%s): %s", f.ToolName, f.Kind, f.Message)
	case f.ToolName != "":
		return fmt.Sprintf("tool %s failed: %s", f.ToolName, f.Message)
	case f.Name != "" && f.Name != "Error" && f.Name != "ToolCallError":
		return f.Name + ": " + f.Message
	default:
		return f.Message
	}
}

func kindMessage(kind string) string {
	switch kind {
	case ErrTimeout:
		return "wall clock time limit exceeded"
	case ErrComputeLimit:
		return "compute time budget exceeded"
	case ErrMemoryLimit:
		return "memory allocation trip line exceeded (best effort)"
	case ErrDataLimit:
		return "cumulative tool data limit exceeded"
	case ErrOutputLimit:
		return "log output limit exceeded"
	case ErrAborted:
		return "execution was cancelled"
	default:
		return kind
	}
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// lineFromStack maps the first stack frame line back to model code by
// removing the wrapper line offset. 0 means unknown.
func lineFromStack(stack string) int {
	m := stackFrameRe.FindStringSubmatch(stack)
	if m == nil {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0
	}
	if n == 1 {
		return 1 // wrapper header line: clamp
	}
	return n - 1
}

// syntaxResult maps a compile error to a run result, correcting the
// wrapper line offset.
func syntaxResult(err error, start time.Time) *RunResult {
	res := &RunResult{Metrics: Metrics{DurationMS: time.Since(start).Milliseconds()}}
	line := 0
	message := err.Error()

	var list parser.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		if pos := list[0].File.Position(list[0].Offset); pos.Line > 0 {
			line = pos.Line
		}
		message = list[0].Message
	} else if m := syntaxLineRe.FindStringSubmatch(message); m != nil {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil {
			line = n
		}
	}
	if line > 1 {
		line--
	} else {
		line = 1
	}
	res.Error = &RunError{Kind: ErrSyntax, Message: message, Line: line}
	return res
}
