// Package policy implements Takumi's approval engine: per-tool,
// per-command decisions (allow / prompt / deny) driven by mode and rules.
// Inspired by Codex's execpolicy crate and Goose's permission store.
package policy

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Mode is the global approval posture.
type Mode string

const (
	// ModeAuto decides per rule; dangerous actions prompt.
	ModeAuto Mode = "auto"
	// ModeApprove prompts on every mutating tool call.
	ModeApprove Mode = "approve"
	// ModePlan is read-only: only read/grep/glob are allowed.
	ModePlan Mode = "plan"
)

// Decision is the policy verdict for one tool call.
type Decision int

const (
	// Allow executes immediately.
	Allow Decision = iota
	// Prompt asks the user (or denies when headless).
	Prompt
	// Deny refuses with a model-visible message.
	Deny
)

// readOnly tools are safe in every mode.
var readOnlyTools = map[string]bool{
	"read": true, "grep": true, "glob": true,
}

// mutating tools change state.
var mutatingTools = map[string]bool{
	"write": true, "edit": true, "bash": true,
}

// dangerousBash matches commands that are destructive or exfiltrate.
// These always prompt, even in auto mode, and are denied headless.
var dangerousBash = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bmkfs\b`),
	regexp.MustCompile(`(?i)\bdd\s+.*of=/dev/`),
	regexp.MustCompile(`(?i):\(\)\s*{\s*:\s*\|\s*:\s*&\s*}\s*;\s*:`), // fork bomb
	regexp.MustCompile(`(?i)\bcurl\b.*\|\s*(ba)?sh\b`),               // curl|sh
	regexp.MustCompile(`(?i)\bwget\b.*\|\s*(ba)?sh\b`),
	regexp.MustCompile(`(?i)\bchmod\s+-R\s+777\s+/`),
	regexp.MustCompile(`(?i)>\s*/dev/sd[a-z]`),
}

// isDangerousBash reports whether cmd looks destructive.
func isDangerousBash(cmd string) bool {
	for _, re := range dangerousBash {
		if re.MatchString(cmd) {
			return true
		}
	}
	return isRecursiveForceRm(cmd)
}

// isRecursiveForceRm detects rm with recursive+force flags in any order:
// "rm -rf /", "rm -fr ~", "rm -r -f x".
func isRecursiveForceRm(cmd string) bool {
	fields := strings.Fields(cmd)
	for i, f := range fields {
		if strings.ToLower(f) != "rm" {
			continue
		}
		// scan following flag args (stop at first non-flag)
		for _, arg := range fields[i+1:] {
			if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
				break
			}
			lower := strings.ToLower(strings.TrimPrefix(arg, "-"))
			if strings.ContainsRune(lower, 'r') && strings.ContainsRune(lower, 'f') {
				return true
			}
		}
		// also catch split flags: rm -r -f
		var seenR, seenF bool
		for _, arg := range fields[i+1:] {
			if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
				break
			}
			lower := strings.ToLower(strings.TrimPrefix(arg, "-"))
			if strings.ContainsRune(lower, 'r') {
				seenR = true
			}
			if strings.ContainsRune(lower, 'f') {
				seenF = true
			}
		}
		if seenR && seenF {
			return true
		}
	}
	return false
}

// CatastrophicRmTarget is the exported wrapper for hasCatastrophicRmTarget.
func CatastrophicRmTarget(cmd string) string {
	return hasCatastrophicRmTarget(cmd)
}

// isUnresolvableRmTarget reports whether an rm target could resolve to a
// catastrophic location: /, /*, ~, $HOME, or a shell variable that — if
// unset or empty — turns "rm -rf $X" into "rm -rf /".
// (Ported from Claude Code's dangerous-rm guard: it blocks removals whose
// target "it cannot resolve, such as a shell variable that, if unset or
// empty, turns this into rm -rf / or rm -rf /*".)
func isUnresolvableRmTarget(target string) bool {
	t := strings.Trim(target, `"'`)
	if t == "" {
		return true // rm -rf with empty target arg
	}
	switch t {
	case "/", "/*", "~", "~/*", ".", "..", "$HOME", "${HOME}", "//":
		return true
	}
	// Bare variable reference: $FOO or ${FOO} — unresolvable statically,
	// could be empty. (Claude Code's key insight.)
	if strings.HasPrefix(t, "$") {
		return true
	}
	return false
}

// hasCatastrophicRmTarget finds "rm -<r><f>" invocations whose target is
// unresolvable (see above). Returns the offending target, or "".
// Only rm in command position counts (start of command or after a shell
// operator) — "echo rm -rf /" is not a removal.
func hasCatastrophicRmTarget(cmd string) string {
	for _, segment := range splitCommands(cmd) {
		fields := strings.Fields(segment)
		if len(fields) == 0 {
			continue
		}
		// allow "sudo rm ..."
		idx := 0
		if strings.ToLower(fields[0]) == "sudo" && len(fields) > 1 {
			idx = 1
		}
		if strings.ToLower(fields[idx]) != "rm" {
			continue
		}
		var recursive, force bool
		j := idx + 1
		for ; j < len(fields); j++ {
			arg := fields[j]
			if !strings.HasPrefix(arg, "-") || arg == "-" || arg == "--" {
				break
			}
			lower := strings.ToLower(strings.TrimPrefix(arg, "-"))
			if strings.ContainsRune(lower, 'r') {
				recursive = true
			}
			if strings.ContainsRune(lower, 'f') {
				force = true
			}
		}
		if !(recursive && force) {
			continue
		}
		for ; j < len(fields); j++ {
			if isUnresolvableRmTarget(fields[j]) {
				return fields[j]
			}
		}
	}
	return ""
}

// splitCommands splits a shell command line into segments at top-level
// operators (; && || | newline). Quoting is handled minimally.
func splitCommands(cmd string) []string {
	var segs []string
	var cur strings.Builder
	var quote rune
	i := 0
	for i < len(cmd) {
		c := rune(cmd[i])
		if quote != 0 {
			cur.WriteRune(c)
			if c == quote {
				quote = 0
			}
			i++
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			cur.WriteRune(c)
		case ';', '\n':
			segs = append(segs, cur.String())
			cur.Reset()
		case '&', '|':
			if i+1 < len(cmd) && rune(cmd[i+1]) == c {
				segs = append(segs, cur.String())
				cur.Reset()
				i++
			} else {
				cur.WriteRune(c)
			}
		default:
			cur.WriteRune(c)
		}
		i++
	}
	segs = append(segs, cur.String())
	return segs
}

// DeclinedError is a typed permission decline. It tunnels through the
// tool layer as a Go error — never as model-visible text — so the model
// cannot argue with or route around a "no". The agent loop recovers it
// at exactly one choke point and aborts the turn cleanly.
// (Ported from opencode's Effect.die(DeclinedError) pattern.)
type DeclinedError struct {
	ToolName string
	Reason   string
}

func (e *DeclinedError) Error() string {
	return "declined: " + e.ToolName + ": " + e.Reason
}

// AsDeclined unwraps err to *DeclinedError, if it is one (direct or wrapped).
func AsDeclined(err error) (*DeclinedError, bool) {
	var d *DeclinedError
	if err == nil {
		return nil, false
	}
	if errors.As(err, &d) {
		return d, true
	}
	return nil, false
}

// Policy is the approval engine.
type Policy struct {
	Mode Mode
	// Sticky remembers "always allow/deny" answers: key -> allow?
	Sticky map[string]bool
	// unanswered counts consecutive unanswered/declined prompts per sticky
	// key. After maxUnansweredPrompts, further prompts for the key auto-deny
	// (prompt-fatigue protection, ported from Claude Code).
	unanswered map[string]int
}

// maxUnansweredPrompts caps re-prompting for the same action.
const maxUnansweredPrompts = 3

// stickyKey builds a stable key for a tool call.
func stickyKey(toolName, args string) string {
	if toolName == "bash" {
		var a struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(args), &a); err == nil {
			return "bash:" + normalizeCmd(a.Command)
		}
	}
	return toolName
}

// normalizeCmd reduces a command to its program + first args for sticky matching.
// Shell wrappers are unwrapped so equivalent commands share a key:
// `bash -lc "ls"` and `/bin/bash -lc "ls"` both normalize to "ls".
// (Ported from Codex's canonicalized approval cache keys.)
func normalizeCmd(cmd string) string {
	fields := strings.Fields(cmd)
	// Unwrap: [sudo] (bash|sh) -c(l) "<inner>" / /bin/bash -lc '<inner>'
	i := 0
	if i < len(fields) && strings.ToLower(fields[i]) == "sudo" {
		i++
	}
	if i < len(fields) && isShellProg(fields[i]) {
		i++
		// skip flags like -c, -lc
		for i < len(fields) && strings.HasPrefix(fields[i], "-") {
			i++
		}
		if i < len(fields) {
			// The rest of the line is the inner command (may be quoted
			// and contain spaces): rejoin, unquote, re-split.
			inner := strings.Trim(strings.Join(fields[i:], " "), `"'`)
			if innerFields := strings.Fields(inner); len(innerFields) > 0 {
				fields = innerFields
				i = 0
			}
		}
	}
	fields = fields[i:]
	if len(fields) > 3 {
		fields = fields[:3]
	}
	return strings.Join(fields, " ")
}

// isShellProg reports whether prog is a POSIX shell binary (any path).
func isShellProg(prog string) bool {
	base := prog
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	switch strings.ToLower(base) {
	case "sh", "bash", "dash", "zsh":
		return true
	}
	return false
}

// New creates a policy for the given mode string.
func New(mode string) *Policy {
	m := Mode(strings.ToLower(mode))
	if m != ModeAuto && m != ModeApprove && m != ModePlan {
		m = ModeAuto
	}
	return &Policy{Mode: m, Sticky: map[string]bool{}, unanswered: map[string]int{}}
}

// isOverlyBroadStickyKey detects allow-rules that are too broad to persist,
// e.g. "bash:*" or "*". (Ported from Claude Code's
// overlyBroadShellAllowsStrippedByEverySession: broad allows are re-stripped
// every session so a user can't permanently disable their own safety.)
func isOverlyBroadStickyKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if k == "" || k == "*" {
		return true
	}
	// "bash:" with an empty/wildcard command pattern
	if k == "bash:" || k == "bash:*" {
		return true
	}
	return false
}

// Check returns the decision for one tool call.
func (p *Policy) Check(toolName, args string) Decision {
	key := stickyKey(toolName, args)
	// Sticky answers win — unless the key is overly broad. Broad allows are
	// re-stripped every session (defense-in-depth, ported from Claude Code).
	if allow, ok := p.Sticky[key]; ok {
		if allow {
			if isOverlyBroadStickyKey(key) {
				delete(p.Sticky, key)
			} else {
				return Allow
			}
		} else {
			return Deny
		}
	}

	if p.Mode == ModePlan {
		if readOnlyTools[toolName] {
			return Allow
		}
		return Deny
	}

	if !readOnlyTools[toolName] && !mutatingTools[toolName] {
		// Unknown tool: fail closed.
		return Deny
	}

	if readOnlyTools[toolName] {
		return Allow
	}

	// Mutating tool from here.
	if p.Mode == ModeApprove {
		return Prompt
	}

	// ModeAuto: bash gets dangerous-pattern screening; write/edit allowed.
	if toolName == "bash" {
		var a struct {
			Command string `json:"command"`
		}
		if err := json.Unmarshal([]byte(args), &a); err == nil {
			// Catastrophic rm target (unresolvable -> /): hard deny.
			if target := hasCatastrophicRmTarget(a.Command); target != "" {
				return Deny
			}
			if isDangerousBash(a.Command) {
				// Prompt-fatigue: stop asking after N unanswered prompts.
				if p.unanswered[key] >= maxUnansweredPrompts {
					return Deny
				}
				return Prompt
			}
		}
		return Allow
	}
	return Allow
}

// RecordPromptOutcome tracks whether a prompted action was approved, so
// repeated declines/unanswered prompts eventually auto-deny (fatigue cap).
func (p *Policy) RecordPromptOutcome(toolName, args string, approved bool) {
	key := stickyKey(toolName, args)
	if approved {
		delete(p.unanswered, key)
		return
	}
	p.unanswered[key]++
}

// RememberSticky records an "always" answer. Overly broad allow-rules are
// refused — they would permanently disable safety for a whole tool class.
func (p *Policy) RememberSticky(toolName, args string, allow bool) {
	key := stickyKey(toolName, args)
	if allow && isOverlyBroadStickyKey(key) {
		return // refuse to persist; session-scoped prompt remains
	}
	p.Sticky[key] = allow
}

// StickyKeyFor exposes the sticky key (used by the agent to record outcomes).
func (p *Policy) StickyKeyFor(toolName, args string) string {
	return stickyKey(toolName, args)
}
