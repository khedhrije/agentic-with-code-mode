package guard

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/dop251/goja"
)

// StaticReport is the deterministic analysis of a model-generated program.
type StaticReport struct {
	ParseOK    bool
	Violations []Violation
	Calls      []StaticCall
	WriteSites int
}

// Violation is one rule breach found by the static analysis.
type Violation struct {
	Code   string `json:"code"`
	Line   int    `json:"line"`
	Detail string `json:"detail"`
}

// StaticCall is one tool invocation detected in the program.
type StaticCall struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
	Write  bool   `json:"write"`
	Line   int    `json:"line"`
	InLoop bool   `json:"in_loop"`
}

// AnalyzeCode validates the program syntax and applies static rules.
// This uses goja's compiler for syntax validation and pattern matching
// for tool call detection. It is deterministic and does not require JEV.
func AnalyzeCode(code string, allowedTools map[string]ToolInfo) *StaticReport {
	report := &StaticReport{ParseOK: true}

	// 1. Syntax validation via goja compiler.
	_, err := goja.Compile("", "(async () => {\n"+code+"\n})()", false)
	if err != nil {
		report.ParseOK = false
		report.Violations = append(report.Violations, Violation{
			Code:   "syntax_error",
			Line:   extractLine(err.Error()),
			Detail: err.Error(),
		})
		return report
	}

	lines := strings.Split(code, "\n")

	// 2. Forbidden identifiers (R4).
	forbiddenIdents := []string{"eval", "Function", "globalThis", "Reflect", "Proxy", "import", "require", "with"}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		for _, ident := range forbiddenIdents {
			// Match as a word boundary, not substring.
			pattern := regexp.MustCompile(`\b` + ident + `\b`)
			if pattern.MatchString(trimmed) && !isInComment(trimmed) {
				report.Violations = append(report.Violations, Violation{
					Code:   "forbidden_construct",
					Line:   i + 1,
					Detail: fmt.Sprintf("forbidden identifier: %s", ident),
				})
			}
		}
	}

	// 3. Forbidden properties (R5).
	forbiddenProps := []string{"constructor", "prototype", "__proto__", "__defineGetter__", "__lookupGetter__"}
	for i, line := range lines {
		for _, prop := range forbiddenProps {
			if strings.Contains(line, prop) && !isInComment(strings.TrimSpace(line)) {
				report.Violations = append(report.Violations, Violation{
					Code:   "forbidden_construct",
					Line:   i + 1,
					Detail: fmt.Sprintf("forbidden property: %s", prop),
				})
			}
		}
	}

	// 4. Tool access rules (R1, R2, R3).
	// R1: tools must be called as tools.<server>.<tool>(args)
	// R2: tools must not be shadowed or reassigned
	// R3: the tool must exist in the allowed set

	// Detect tools.X.Y(...) calls.
	callPattern := regexp.MustCompile(`(?:await\s+)?tools\.([a-zA-Z_][a-zA-Z0-9_]*)\.([a-zA-Z_][a-zA-Z0-9_]*)\s*\(`)
	callMatches := callPattern.FindAllStringSubmatchIndex(code, -1)

	// Detect loop constructs for line ranges.
	loopRanges := detectLoops(code)

	for _, match := range callMatches {
		server := code[match[2]:match[3]]
		tool := code[match[4]:match[5]]
		fullName := server + "." + tool
		line := lineOfIndex(code, match[0])

		info, known := allowedTools[fullName]
		if !known {
			report.Violations = append(report.Violations, Violation{
				Code:   "unknown_tool",
				Line:   line,
				Detail: fullName,
			})
			continue
		}

		inLoop := isInLoopRange(loopRanges, match[0])
		report.Calls = append(report.Calls, StaticCall{
			Server: server,
			Tool:   tool,
			Write:  info.Write,
			Line:   line,
			InLoop: inLoop,
		})
	}

	// R1: detect tools accessed with brackets.
	bracketPattern := regexp.MustCompile(`tools\s*\[`)
	if bracketPattern.MatchString(code) {
		report.Violations = append(report.Violations, Violation{
			Code:   "tools_dynamic_access",
			Line:   lineOfIndex(code, bracketPattern.FindStringIndex(code)[0]),
			Detail: "tools accessed with bracket notation",
		})
	}

	// R2: detect tools being assigned or passed as a value.
	shadowPatterns := []string{
		`\bconst\s+(\w+)\s*=\s*tools\b`,
		`\blet\s+(\w+)\s*=\s*tools\b`,
		`\bvar\s+(\w+)\s*=\s*tools\b`,
		`\bfunction\s+\w*\s*\(\s*tools\s*\)`,
		`\b(?:\w+)\s*\(\s*tools\s*[,)]`,
	}
	for i, line := range lines {
		for _, pattern := range shadowPatterns {
			if regexp.MustCompile(pattern).MatchString(line) {
				report.Violations = append(report.Violations, Violation{
					Code:   "tools_shadowing",
					Line:   i + 1,
					Detail: "tools reassigned or passed as argument",
				})
			}
		}
	}

	// Detect destructure: const {server} = tools
	destructurePattern := regexp.MustCompile(`\b(?:const|let|var)\s*\{[^}]*\}\s*=\s*tools`)
	if destructurePattern.MatchString(code) {
		report.Violations = append(report.Violations, Violation{
			Code:   "tools_dynamic_access",
			Line:   lineOfIndex(code, destructurePattern.FindStringIndex(code)[0]),
			Detail: "tools destructured",
		})
	}

	// 5. Detect loop callbacks (map/forEach with tool calls).
	callbackLoopPattern := regexp.MustCompile(`(?:map|forEach|filter|reduce|some|every|flatMap|Promise\.all(?:Settled)?)\s*\(`)
	callbackRanges := detectCallbackLoops(code, callbackLoopPattern)

	// Mark calls that are inside callback ranges as in-loop.
	for i := range report.Calls {
		if !report.Calls[i].InLoop {
			pos := findCallPosition(code, report.Calls[i])
			if pos >= 0 && isInLoopRange(callbackRanges, pos) {
				report.Calls[i].InLoop = true
			}
		}
	}

	// Count write sites.
	for _, call := range report.Calls {
		if call.Write {
			report.WriteSites++
		}
	}

	return report
}

// DecideGate2a applies the static analysis truth table.
func DecideGate2a(report *StaticReport, turn *TurnState, config *Config) Verdict {
	v := Verdict{Gate: "code_static"}

	// Rule 1: parse failure.
	if !report.ParseOK {
		v.Decision = DecisionRetry
		v.Reasons = []string{"syntax_error"}
		v.Notices = []Notice{{
			Code: "syntax_error",
			Text: "Le programme ne se compile pas. Corrigez-le.",
		}}
		return v
	}

	// Rule 2: dynamic access, shadowing, forbidden constructs.
	for _, viol := range report.Violations {
		switch viol.Code {
		case "tools_dynamic_access", "tools_shadowing", "forbidden_construct":
			v.Decision = DecisionRetry
			v.Reasons = append(v.Reasons, viol.Code)
			v.Notices = append(v.Notices, Notice{
				Code: viol.Code,
				Text: fmt.Sprintf("Construction refusée ligne %d : %s. Appelez les outils uniquement sous la forme `await tools.serveur.outil(args)`.", viol.Line, viol.Detail),
			})
		}
	}
	if v.Decision == DecisionRetry {
		return v
	}

	// Rule 3: unknown tool.
	for _, viol := range report.Violations {
		if viol.Code == "unknown_tool" {
			v.Decision = DecisionRetry
			v.Reasons = append(v.Reasons, "unknown_tool")
			v.Notices = append(v.Notices, Notice{
				Code: "unknown_tool",
				Text: fmt.Sprintf("L'outil %s n'existe pas. Utilisez search_tools.", viol.Detail),
			})
		}
	}
	if v.Decision == DecisionRetry {
		return v
	}

	// Rule 4: write in loop.
	for _, call := range report.Calls {
		if call.Write && call.InLoop {
			v.Decision = DecisionBlock
			v.Reasons = []string{"write_in_loop"}
			v.Notices = []Notice{{
				Code: "write_in_loop",
				Text: "Les écritures en boucle ne sont pas autorisées.",
			}}
			return v
		}
	}

	// Rule 5: too many write sites.
	maxWrites := config.MaxWritesPerExec
	if turn != nil && turn.GetVigilance() {
		maxWrites = 1
	}
	if report.WriteSites > maxWrites {
		v.Decision = DecisionBlock
		v.Reasons = []string{"write_budget_exceeded"}
		v.Notices = []Notice{{
			Code: "write_budget_exceeded",
			Text: fmt.Sprintf("Le programme contient trop d'écritures (%d, maximum %d).", report.WriteSites, maxWrites),
		}}
		return v
	}

	// Rule 6: tainted + write + not explicitly requested.
	if report.WriteSites > 0 && turn != nil && turn.GetTainted() {
		intent := turn.GetWriteIntent()
		if intent != TriYes {
			v.Decision = DecisionBlock
			v.Reasons = []string{"tainted_write"}
			v.Notices = []Notice{{
				Code: "tainted_write",
				Text: "Des données non fiables ont été lues dans ce tour ; aucune écriture non demandée explicitement n'est possible.",
			}}
			return v
		}
	}

	// Rule 7: writes without write intent.
	if report.WriteSites > 0 && turn != nil {
		intent := turn.GetWriteIntent()
		if intent == TriNo {
			v.Decision = DecisionBlock
			v.Reasons = []string{"write_without_intent"}
			v.Notices = []Notice{{
				Code: "write_without_intent",
				Text: "La demande ne comporte aucune écriture ; le programme ne doit appeler que des outils de lecture.",
			}}
			return v
		}
	}

	// Rule 8: pass.
	v.Decision = DecisionPass
	return v
}

// AllowedToolsFromStatic extracts the set of tools called in the program.
func AllowedToolsFromStatic(report *StaticReport) map[string]bool {
	set := make(map[string]bool, len(report.Calls))
	for _, call := range report.Calls {
		set[call.Server+"."+call.Tool] = true
	}
	return set
}

// Helper functions.

func isInComment(line string) bool {
	return strings.HasPrefix(line, "//") || strings.HasPrefix(line, "/*") || strings.HasPrefix(line, "*")
}

func lineOfIndex(code string, index int) int {
	return strings.Count(code[:index], "\n") + 1
}

func extractLine(errMsg string) int {
	// goja errors contain "line:N" or "at line N".
	for _, pattern := range []string{`line:(\d+)`, `line (\d+)`, `:(\d+):\d`} {
		re := regexp.MustCompile(pattern)
		if match := re.FindStringSubmatch(errMsg); match != nil {
			var line int
			fmt.Sscanf(match[1], "%d", &line)
			return line
		}
	}
	return 0
}

type loopRange struct {
	start, end int // byte offsets
}

func detectLoops(code string) []loopRange {
	var ranges []loopRange
	loopKeywords := []string{"for", "while", "do"}
	for _, kw := range loopKeywords {
		pattern := regexp.MustCompile(`\b` + kw + `\b`)
		matches := pattern.FindAllStringIndex(code, -1)
		for _, m := range matches {
			// Find the closing brace of the loop body.
			end := findMatchingBrace(code, m[1])
			if end > m[1] {
				ranges = append(ranges, loopRange{start: m[0], end: end})
			}
		}
	}
	return ranges
}

func detectCallbackLoops(code string, callbackPattern *regexp.Regexp) []loopRange {
	var ranges []loopRange
	matches := callbackPattern.FindAllStringIndex(code, -1)
	for _, m := range matches {
		end := findMatchingParen(code, m[1]-1)
		if end > m[1] {
			ranges = append(ranges, loopRange{start: m[0], end: end})
		}
	}
	return ranges
}

func isInLoopRange(ranges []loopRange, pos int) bool {
	for _, r := range ranges {
		if pos >= r.start && pos <= r.end {
			return true
		}
	}
	return false
}

func findMatchingBrace(code string, openPos int) int {
	depth := 0
	for i := openPos; i < len(code); i++ {
		switch code[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(code)
}

func findMatchingParen(code string, openPos int) int {
	depth := 0
	for i := openPos; i < len(code); i++ {
		switch code[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(code)
}

func findCallPosition(code string, call StaticCall) int {
	pattern := regexp.MustCompile(
		regexp.QuoteMeta("tools."+call.Server+"."+call.Tool) + `\s*\(`)
	match := pattern.FindStringIndex(code)
	if match != nil {
		return match[0]
	}
	return -1
}
