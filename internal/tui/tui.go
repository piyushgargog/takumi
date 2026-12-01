// Package tui implements Takumi's interactive terminal UI on bubbletea.
package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"gopkg.in/yaml.v3"

	"takumi/internal/compact"
	"takumi/internal/config"
	"takumi/internal/core"
	"takumi/internal/policy"
	"takumi/internal/providers"
	"takumi/internal/session"
	"takumi/internal/skills"
)

// Styles — Hermes warmth + Claude Code structure.
// These are package vars so /theme can swap them at runtime.
var (
	// Brand: warm gold (Hermes) — the #1 beauty differentiator
	brandStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFBF00"))
	goldStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFD700"))
	bronzeStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#CD7F32"))
	// Semantic
	permStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#B1B9F9")) // periwinkle
	dimStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#505050"))
	inactStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#999999"))
	okStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#4EBA65"))
	errStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF6B80"))
	warnStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFC107"))
	// Tool rendering
	toolStyle = lipgloss.NewStyle().Bold(true) // ⏺ ToolName — bold, default fg
	diffAdd   = lipgloss.NewStyle().Foreground(lipgloss.Color("#38A660"))
	diffDel   = lipgloss.NewStyle().Foreground(lipgloss.Color("#B3596B"))
	bashStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF0087")) // hot pink bash border
	// Legacy aliases
	titleStyle     = brandStyle
	userStyle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#B1B9F9"))
	assistantStyle = brandStyle
)

// theme is a named color set; /theme cycles between them.
type theme struct {
	name       string
	perm       string
	subtle     string
	inactive   string
	success    string
	error      string
	warning    string
	diffAdd    string
	diffDel    string
	userAccent string
}

var themes = []theme{
	{name: "dark", perm: "#B1B9F9", subtle: "#505050", inactive: "#999999",
		success: "#4EBA65", error: "#FF6B80", warning: "#FFC107",
		diffAdd: "#38A660", diffDel: "#B3596B", userAccent: "#B1B9F9"},
	{name: "light", perm: "#5769F7", subtle: "#AFAFAF", inactive: "#777777",
		success: "#2C7A39", error: "#AB2B3F", warning: "#966C1E",
		diffAdd: "#1E7A34", diffDel: "#C92A42", userAccent: "#5769F7"},
}

// setTheme swaps the package styles to the named theme.
func setTheme(name string) string {
	t := themes[0]
	for _, th := range themes {
		if th.name == name {
			t = th
		}
	}
	permStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.perm))
	dimStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.subtle))
	inactStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.inactive))
	okStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.success))
	errStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.error))
	warnStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(t.warning))
	diffAdd = lipgloss.NewStyle().Foreground(lipgloss.Color(t.diffAdd))
	diffDel = lipgloss.NewStyle().Foreground(lipgloss.Color(t.diffDel))
	userStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(t.userAccent))
	assistantStyle = brandStyle
	titleStyle = brandStyle
	return t.name
}

// version is the takumi release string shown in /status and /version.
const version = "v0.2.0"

// spinnerVerbs — whimsical gerunds (Claude Code pattern; subset of the ~150-word list).
var spinnerVerbs = []string{
	"Leavening", "Boondoggling", "Julienning", "Meandering", "Cogitating",
	"Churning", "Beboppin'", "Saut\u00e9ing", "Flibbertigibbeting", "Prestidigitating",
	"Razzle-dazzling", "Accomplishing", "Deliberating", "Ruminating", "Noodling",
}

// kaomojiFaces — Hermes pattern: rotating faces for the spinner.
var kaomojiFaces = []string{
	"(◔_◔)", "(¬‿¬)", "( •_•)>⌐■-■", "(⌐■_■)", "(´･_･`)", "◉_◉",
	"(°ロ°)", "( ˘⌣˘)♡", "ヽ(>∀<☆)☆", "٩(๑❛ᴗ❛๑)۶", "(⊙_⊙)", "(｡•́︿•̀｡)",
}

// agentEventMsg carries a core.Event from the agent goroutine.
type agentEventMsg struct{ event core.Event }

// approvalReq is sent by the agent's approver to the UI; resp carries the verdict.
type approvalReq struct {
	toolName string
	args     string
	resp     chan approvalResp
}

type approvalResp struct {
	allow  bool
	sticky bool // remember as "always allow/deny"
}

// approvalMsg delivers a pending approval request to the Update loop.
type approvalMsg struct{ req *approvalReq }

// agentFinishedMsg signals the agent goroutine exited, carrying the
// updated conversation history for multi-turn memory.
type agentFinishedMsg struct {
	err     error
	history []providers.Message
}

// summarizeFinishedMsg delivers a /compact or /recap summarization result.
type summarizeFinishedMsg struct {
	summary   string
	recapOnly bool // true for /recap: show recap, keep history
	err       error
}

// Model is the bubbletea model for the chat UI.
type Model struct {
	agent    *core.Agent
	viewport viewport.Model
	input    textarea.Model
	events   chan core.Event
	history  []providers.Message

	lines    []string // rendered chat lines
	running  bool
	cancel   context.CancelFunc
	finished chan agentFinishedMsg
	// runErrShown dedupes run-failure rendering: the same error arrives both
	// as a core.EventError event and as the agent.Run return value carried by
	// agentFinishedMsg. Reset at the start of each run.
	runErrShown bool
	// approval flow
	pol          *policy.Policy
	approvalCh   chan *approvalReq
	pendingAppr  *approvalReq
	ready        bool
	width        int
	height       int
	status       string
	providerName string
	newProvider  func(model string) providers.Provider
	modelName    string
	totalIn      int
	totalOut     int
	toolWaiting  bool
	spinnerVerb  string
	kaomoji      string
	// session stats for /usage
	turns     int
	toolCalls int
	// /goal
	goal string
	// /brief: request concise answers
	brief bool
	// /focus: hide tool-call detail lines
	focusMode bool
	// /theme
	themeName string
	// /add-dir: extra allowed directories (display only for now)
	extraDirs []string
	// session persistence
	sess *session.Session
	// /vim: vim input mode (persisted per session)
	vimMode bool
	// /autocompact: auto-compact threshold in estimated tokens (0 = off)
	autocompactTokens int
	// Compaction tuning (Pi's reserveTokens/keepRecentTokens pattern).
	keepRecentTokens int
	reserveTokens    int
	contextWindow    int
	// compactCut/compactKept stage the cut point while a /compact
	// summarization is in flight.
	compactCut  int
	compactKept []providers.Message
	// /skill:<name> invocation counts (for /skill-doctor)
	skillUses map[string]int
	// per-tool call counts (for /insights)
	toolUse map[string]int
}

// New creates the TUI model.
func New(agent *core.Agent, providerName, modelName string) Model {
	ta := textarea.New()
	ta.Placeholder = "Type something…  (/help for commands)"
	ta.Focus()
	ta.CharLimit = 8000
	ta.SetHeight(3)

	vp := viewport.New(80, 20)

	m := Model{
		agent:            agent,
		viewport:         vp,
		input:            ta,
		events:           make(chan core.Event, 128),
		finished:         make(chan agentFinishedMsg, 1),
		approvalCh:       make(chan *approvalReq),
		status:           fmt.Sprintf("takumi · %s · %s", providerName, modelName),
		providerName:     providerName,
		modelName:        modelName,
		themeName:        "dark",
		keepRecentTokens: compact.DefaultKeepRecentTokens,
		reserveTokens:    compact.DefaultReserveTokens,
		contextWindow:    200000,
		sess:             session.New(providerName, modelName),
		pol:              policy.New("auto"), // Run() replaces with the configured policy
		skillUses:        map[string]int{},
		toolUse:          map[string]int{},
	}
	// Welcome box (Claude Code pattern: rounded frame, two columns).
	m.appendLine(renderWelcome(providerName, modelName))
	m.appendLine(dimStyle.Render("Type a task, or /help for commands. Ctrl+C interrupts the agent."))
	return m
}

// Run starts the bubbletea program with an interactive approver wired to pol.
// newProvider rebuilds the provider for a different model (/model switching);
// it may be nil, in which case /model with an argument is refused.
func Run(agent *core.Agent, pol *policy.Policy, providerName, modelName string, newProvider func(string) providers.Provider) error {
	m := New(agent, providerName, modelName)
	m.pol = pol
	m.newProvider = newProvider
	approvalCh := m.approvalCh
	agent.SetPolicy(pol, func(ctx context.Context, tc providers.ToolCall) (bool, error) {
		req := &approvalReq{toolName: tc.Name, args: tc.Arguments, resp: make(chan approvalResp, 1)}
		select {
		case approvalCh <- req:
		case <-ctx.Done():
			return false, ctx.Err()
		}
		select {
		case r := <-req.resp:
			if r.sticky {
				pol.RememberSticky(tc.Name, tc.Arguments, r.allow)
			}
			return r.allow, nil
		case <-ctx.Done():
			return false, ctx.Err()
		}
	})
	p := tea.NewProgram(m, tea.WithAltScreen())
	_, err := p.Run()
	return err
}

func (m Model) Init() tea.Cmd {
	return textarea.Blink
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.ready = true
		headerH, inputH := 3, 6
		m.viewport.Width = msg.Width
		m.viewport.Height = msg.Height - headerH - inputH
		m.input.SetWidth(msg.Width - 4)
		m.viewport.SetContent(strings.Join(m.lines, "\n"))
		m.viewport.GotoBottom()

	case tea.KeyMsg:
		switch msg.Type {
		case tea.KeyCtrlC:
			if m.running {
				m.cancelRun("interrupted")
				return m, nil
			}
			return m, tea.Quit
		case tea.KeyEnter:
			if m.pendingAppr != nil {
				text := strings.ToLower(strings.TrimSpace(m.input.Value()))
				m.input.Reset()
				m.answerApproval(text)
				m.viewport.SetContent(strings.Join(m.lines, "\n"))
				m.viewport.GotoBottom()
				break
			}
			if m.running {
				// Steering (Pi pattern): inject the message mid-run at the
				// next turn boundary instead of queuing a new run.
				text := strings.TrimSpace(m.input.Value())
				m.input.Reset()
				if text != "" && !strings.HasPrefix(text, "/") {
					m.agent.Steer(text)
					m.appendLine(userStyle.Render("you (steered): ") + text)
					m.viewport.SetContent(strings.Join(m.lines, "\n"))
					m.viewport.GotoBottom()
				}
				break
			}
			text := strings.TrimSpace(m.input.Value())
			m.input.Reset()
			if text == "" {
				break
			}
			if strings.HasPrefix(text, "/") {
				quit, cmd := m.handleCommand(text)
				if quit {
					return m, tea.Quit
				}
				m.viewport.SetContent(strings.Join(m.lines, "\n"))
				m.viewport.GotoBottom()
				if cmd != nil {
					cmds = append(cmds, cmd)
				}
				break
			}
			m.appendLine("")
			m.appendLine(userStyle.Render("you: ") + text)
			m.history = append(m.history, providers.Message{Role: providers.RoleUser, Content: text})
			m.startRun()
			cmds = append(cmds, waitEventCmd(m.events), waitFinishCmd(m.finished), waitApprovalCmd(m.approvalCh))
		}

	case agentEventMsg:
		// Differential render: only push to the viewport when the rendered
		// lines actually changed. Streaming deltas mutate the last line in
		// place, tool events append lines; no-op events (e.g. focus-mode
		// skips, empty deltas) skip the O(n) re-join entirely. Comparing
		// the line count plus the last line's content is complete: every
		// mutation in handleAgentEvent touches the tail or appends.
		linesBefore, lastBefore := len(m.lines), lastLine(m.lines)
		m.handleAgentEvent(msg.event)
		if len(m.lines) != linesBefore || lastLine(m.lines) != lastBefore {
			m.viewport.SetContent(strings.Join(m.lines, "\n"))
			m.viewport.GotoBottom()
		}
		if m.running {
			cmds = append(cmds, waitEventCmd(m.events))
		}

	case approvalMsg:
		m.pendingAppr = msg.req
		m.appendLine("")
		// Claude Code permission dialog pattern.
		m.appendLine(dimStyle.Render(strings.Repeat("─", 60)))
		m.appendLine(" " + toolCardTitle(msg.req.toolName))
		m.appendLine("")
		m.appendLine(dimStyle.Render("   " + shortenArgs(msg.req.args)))
		m.appendLine(dimStyle.Render(strings.Repeat("╌", 60)))
		m.appendLine("")
		m.appendLine(warnStyle.Render(" Do you want to proceed?"))
		m.appendLine(permStyle.Render(" ❯ 1. Yes"))
		m.appendLine(dimStyle.Render("   2. Yes, and don't ask again for " + msg.req.toolName))
		m.appendLine(dimStyle.Render("   3. No"))
		m.appendLine("")
		m.appendLine(dimStyle.Render(" Esc to cancel · Tab to amend"))
		m.viewport.SetContent(strings.Join(m.lines, "\n"))
		m.viewport.GotoBottom()
		cmds = append(cmds, waitApprovalCmd(m.approvalCh))

	case agentFinishedMsg:
		m.running = false
		if msg.history != nil {
			m.history = msg.history
		}
		if msg.err != nil && !isCancel(msg.err) {
			m.showRunError(msg.err)
		}
		// Auto-save the session after each completed turn.
		m.saveSession()
		// Auto-compact if the threshold is set and exceeded.
		if acCmd := m.checkAutocompact(); acCmd != nil {
			cmds = append(cmds, acCmd)
		}
		m.viewport.SetContent(strings.Join(m.lines, "\n"))
		m.viewport.GotoBottom()

	case summarizeFinishedMsg:
		m.running = false
		if msg.err != nil && !isCancel(msg.err) {
			m.appendLine(errStyle.Render("  summarize failed: " + msg.err.Error()))
		} else if msg.summary == "" {
			m.appendLine(warnStyle.Render("  empty summary — history unchanged"))
		} else if msg.recapOnly {
			m.appendLine(toolStyle.Render("  recap: ") + msg.summary)
		} else {
			// Replace only the pre-cut history with the summary; recent
			// messages are kept verbatim (Pi's cut-point compaction).
			summary := providers.Message{
				Role:    providers.RoleUser,
				Content: "[Summary of earlier conversation]\n" + msg.summary,
			}
			if m.compactCut > 0 && len(m.compactKept) > 0 {
				m.history = append([]providers.Message{summary}, m.compactKept...)
				m.appendLine(okStyle.Render(fmt.Sprintf("  compacted: %d messages summarized, %d kept verbatim",
					m.compactCut, len(m.compactKept))))
			} else {
				m.history = []providers.Message{summary}
				m.appendLine(okStyle.Render("  compacted: history replaced with summary"))
			}
			m.compactCut = 0
			m.compactKept = nil
			m.saveSession()
		}
		m.viewport.SetContent(strings.Join(m.lines, "\n"))
		m.viewport.GotoBottom()
	}

	// Update sub-models.
	var cmd tea.Cmd
	m.viewport, cmd = m.viewport.Update(msg)
	cmds = append(cmds, cmd)
	m.input, cmd = m.input.Update(msg)
	cmds = append(cmds, cmd)

	return m, tea.Batch(cmds...)
}

func (m Model) View() string {
	if !m.ready {
		return "starting…"
	}
	var sb strings.Builder
	sb.WriteString(titleStyle.Render("◈ takumi"))
	mode := ""
	if m.pol != nil {
		mode = "  [" + string(m.pol.Mode) + "]"
	}
	if m.vimMode {
		mode += "  [vim]"
	}
	sb.WriteString(dimStyle.Render("  " + m.statusShort() + mode))
	sb.WriteString("\n\n")
	sb.WriteString(m.viewport.View())
	sb.WriteString("\n\n")
	// Goal bar (Hermes pattern): ⊙ goal · N/M turns · <title>
	if m.goal != "" {
		sb.WriteString(brandStyle.Render("⊙ goal") + dimStyle.Render(" · "+m.goal) + "\n")
	}
	if m.running {
		if m.spinnerVerb == "" {
			m.spinnerVerb = pickSpinnerVerb()
			m.kaomoji = pickKaomoji()
		}
		sb.WriteString(brandStyle.Render("  "+m.kaomoji+" "+m.spinnerVerb+"...") + dimStyle.Render(" (Ctrl+C to interrupt)"))
	} else {
		m.spinnerVerb = ""
		sb.WriteString(m.input.View())
	}
	return sb.String()
}

func (m *Model) statusShort() string {
	s := m.status
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

func (m *Model) appendLine(s string) {
	m.lines = append(m.lines, s)
}

// startRun launches the agent loop in a goroutine.
func (m *Model) startRun() {
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.running = true
	m.runErrShown = false
	m.appendLine(assistantStyle.Render("takumi: "))
	events := m.events
	finished := m.finished
	history := append([]providers.Message{}, m.history...)
	agent := m.agent
	go func() {
		newHistory, err := agent.Run(ctx, history, func(e core.Event) {
			select {
			case events <- e:
			case <-ctx.Done():
			}
		})
		select {
		case finished <- agentFinishedMsg{err: err, history: newHistory}:
		case <-ctx.Done():
		}
	}()
}

// cancelRun stops the in-flight agent turn.
func (m *Model) cancelRun(reason string) {
	if m.cancel != nil {
		m.cancel()
	}
	m.running = false
	m.appendLine(dimStyle.Render("[" + reason + "]"))
	m.viewport.SetContent(strings.Join(m.lines, "\n"))
	m.viewport.GotoBottom()
}

// showRunError renders an agent-run failure exactly once per run. The same
// failure arrives twice per run — once as a core.EventError event and once as
// the agent.Run return value in agentFinishedMsg — with different wrapping,
// so string comparison can't dedupe them. A per-run bool can.
func (m *Model) showRunError(err error) {
	if m.runErrShown {
		return
	}
	m.runErrShown = true
	m.appendLine(errStyle.Render("error: " + err.Error()))
}

// handleAgentEvent renders one agent event and syncs history bookkeeping.
func (m *Model) handleAgentEvent(e core.Event) {
	switch e.Type {
	case core.EventTextDelta:
		// Append to the last line (the "takumi:" line or continuation).
		if len(m.lines) == 0 {
			m.lines = append(m.lines, "")
		}
		m.lines[len(m.lines)-1] += e.Text
	case core.EventToolStart:
		m.toolCalls++
		if m.toolUse == nil {
			m.toolUse = map[string]int{}
		}
		m.toolUse[e.ToolName]++
		if m.focusMode {
			break // focus view: hide tool-call details
		}
		// Claude Code pattern: ⏺ ToolName(args)
		m.appendLine(toolStyle.Render("⏺ "+e.ToolName) + dimStyle.Render("("+shortenArgs(e.ToolArgs)+")"))
		m.appendLine(dimStyle.Render("⎿  Waiting..."))
		m.toolWaiting = true
	case core.EventToolResult:
		// Replace the "Waiting..." line with the result (Claude Code: ⎿  <result>).
		if m.toolWaiting && len(m.lines) > 0 && !m.focusMode {
			m.lines = m.lines[:len(m.lines)-1]
			m.toolWaiting = false
		}
		m.toolWaiting = false
		if m.focusMode {
			break
		}
		if e.ToolErr != nil {
			m.appendLine(errStyle.Render("⎿  ✘ " + e.ToolErr.Error()))
		} else {
			out := strings.TrimSpace(e.Output)
			if out == "" {
				out = "(no output)"
			}
			m.appendLine(dimStyle.Render("⎿  " + firstLine(out, 120)))
		}
	case core.EventTurnEnd:
		m.turns++
		if !m.focusMode {
			m.appendLine(dimStyle.Render(fmt.Sprintf("— turn %d —", e.Turn)))
		}
	case core.EventDeclined:
		m.appendLine(warnStyle.Render(fmt.Sprintf("⊘ %s declined: %s", e.ToolName, e.Decline.Reason)))
	case core.EventDone:
		// History syncs via agentFinishedMsg; stop re-arming the event waiter.
		if e.Usage != nil {
			m.totalIn += e.Usage.InputTokens
			m.totalOut += e.Usage.OutputTokens
			m.appendLine(dimStyle.Render(fmt.Sprintf("[tokens: %d in / %d out]", e.Usage.InputTokens, e.Usage.OutputTokens)))
		}
		m.running = false
	case core.EventError:
		if e.Err != nil && !isCancel(e.Err) {
			m.showRunError(e.Err)
		}
		m.running = false
	}
}

// slashCommands is the full command palette (Claude Code parity).
// Commands marked (stub) need infrastructure that doesn't exist yet and
// say so honestly instead of faking it.
var slashCommands = []struct{ name, desc string }{
	// Session / context
	{"/help", "Show help and available commands"},
	{"/clear", "Start a new session (current one is saved to disk)"},
	{"/compact", "Summarize the conversation so far to free context"},
	{"/context", "Show context usage as a visual bar"},
	{"/export", "Export the transcript to a markdown file"},
	{"/recap", "Generate a one-line session recap"},
	{"/resume", "List saved sessions, or resume one by id"},
	{"/continue", "Resume the most recent session"},
	{"/branch", "Branch this conversation into a new session"},
	{"/tree", "Show the session branching tree"},
	{"/rename", "Rename the current session"},
	{"/fork", "Copy session into a background session (no background sessions yet)"},
	{"/stop", "Stop this background session (no background sessions yet)"},
	// Model / mode
	{"/model", "Show or switch the model for this session"},
	{"/plan", "Toggle plan mode (read-only approvals)"},
	{"/effort", "Set effort level: low | medium | high (turn caps)"},
	{"/brief", "Toggle brief-only answers"},
	{"/focus", "Toggle focus view: prompts and responses only"},
	// Permissions / config
	{"/permissions", "Show permission mode and sticky allow/deny rules"},
	{"/config", "Show config file location and key settings"},
	{"/hooks", "List configured hooks"},
	{"/skills", "List available skills"},
	{"/mcp", "List configured MCP servers"},
	{"/memory", "Show project memory (AGENTS.md) if present"},
	{"/theme", "Cycle theme (dark/light)"},
	{"/init", "Scaffold an AGENTS.md file in the working directory"},
	{"/doctor", "Check installation health"},
	// Status / usage
	{"/status", "Show version, model, provider, and tool statuses"},
	{"/usage", "Show session token usage and activity stats"},
	{"/version", "Print the running version"},
	// Working directory
	{"/cd", "Change the session working directory"},
	{"/add-dir", "Add an extra working directory"},
	// Misc
	{"/copy", "Copy the last assistant response to the clipboard"},
	{"/goal", "Set or show the session goal"},
	{"/skill", "Invoke a skill: /skill <name> [task]"},
	{"/skill-doctor", "Show skills and which were never invoked"},
	{"/session", "Show current session info"},
	{"/import", "Import a session from a JSON file"},
	{"/insights", "Analytics across all saved sessions"},
	{"/keybindings", "Show keyboard shortcuts"},
	{"/autocompact", "Set auto-compact token threshold (0 = off)"},
	{"/compaction", "Show/tune compaction settings (keep/reserve tokens)"},
	{"/vim", "Toggle vim input mode"},
	{"/login", "Save a provider API key to config"},
	{"/logout", "Remove a saved provider API key"},
	{"/bug", "Report a bug (saved to ~/.takumi/feedback.md)"},
	{"/feedback", "Send feedback (saved to ~/.takumi/feedback.md)"},
	{"/exit", "Exit takumi"},
	{"/quit", "Exit takumi"},
	// Claude Code-specific: no Takumi equivalent
	{"/upgrade", "Claude Code-specific: no Takumi equivalent"},
	{"/teleport", "Claude Code-specific: no Takumi equivalent"},
	{"/ide", "Claude Code-specific: no Takumi equivalent"},
	{"/voice", "Claude Code-specific: no Takumi equivalent"},
	{"/plugin", "Claude Code-specific: no Takumi equivalent"},
	{"/background", "Claude Code-specific: no Takumi equivalent"},
	{"/tasks", "Claude Code-specific: no Takumi equivalent"},
	{"/subtask", "Claude Code-specific: no Takumi equivalent"},
	{"/list-agents", "Claude Code-specific: no Takumi equivalent"},
	{"/radio", "Claude Code-specific: no Takumi equivalent"},
	{"/daemon", "Claude Code-specific: no Takumi equivalent"},
	{"/loops", "Claude Code-specific: no Takumi equivalent"},
	{"/chrome", "Claude Code-specific: no Takumi equivalent"},
	{"/wellbeing", "Claude Code-specific: no Takumi equivalent"},
	{"/powerup", "Claude Code-specific: no Takumi equivalent"},
	{"/stickers", "Claude Code-specific: no Takumi equivalent"},
}

// claudeOnly marks commands that exist in Claude Code but have no Takumi
// equivalent. They are registered so /help is complete, and they answer
// honestly instead of pretending to work.
var claudeOnly = map[string]bool{
	"/upgrade": true, "/teleport": true,
	"/ide": true, "/chrome": true, "/voice": true, "/radio": true,
	"/wellbeing": true, "/breaks": true, "/powerup": true, "/stickers": true,
	"/plugin": true, "/plugins": true, "/marketplace": true, "/daemon": true,
	"/loops": true, "/autofix-pr": true, "/security-review": true,
	"/ultrareview": true, "/ultraplan": true, "/advisor": true,
	"/background": true, "/bg": true, "/tasks": true, "/bashes": true,
	"/subtask": true, "/list-agents": true, "/peers": true,
	"/btw": true, "/color": true,
	"/tui": true, "/scroll-speed": true, "/privacy-settings": true,
	"/usage-credits": true, "/rate-limit-options": true,
	"/agents": true,
}

// needsPersistence marks commands that require infrastructure
// Takumi does not have yet (background sessions).
var needsPersistence = map[string]bool{
	"/fork": true, "/stop": true,
}

// handleCommand processes slash commands.
// Returns (quit, cmd): quit exits the app, cmd is an optional follow-up command
// (used by /compact and /recap to wait for the summarization result).
func (m *Model) handleCommand(cmd string) (bool, tea.Cmd) {
	parts := strings.Fields(cmd)
	name := parts[0]
	args := parts[1:]

	// /skill[:name] — invoke a skill (tracked for /skill-doctor).
	// Must come before the claudeOnly check.
	if name == "/skill" || strings.HasPrefix(name, "/skill:") {
		return m.runSkillCommand(name, args)
	}

	if claudeOnly[name] {
		m.appendLine(dimStyle.Render("  " + name + " is Claude Code-specific — no Takumi equivalent."))
		m.syncViewport()
		return false, nil
	}
	if needsPersistence[name] {
		m.appendLine(warnStyle.Render("  " + name + " needs background sessions, which Takumi doesn't have yet."))
		m.syncViewport()
		return false, nil
	}

	switch name {
	case "/quit", "/q", "/exit":
		return true, nil

	case "/clear":
		// Save the current session, then start a fresh one (new id).
		m.saveSession()
		m.sess = session.New(m.providerName, m.modelName)
		m.history = nil
		m.lines = nil
		m.totalIn, m.totalOut = 0, 0
		m.turns, m.toolCalls = 0, 0
		m.goal = ""
		m.appendLine(dimStyle.Render("  new session " + m.sess.ID + " (previous saved to disk)"))

	case "/resume":
		if len(args) == 0 {
			m.listSessions()
			break
		}
		s, err := session.Load(args[0])
		if err != nil {
			m.appendLine(errStyle.Render("  " + err.Error()))
			break
		}
		m.saveSession()
		m.lines = nil
		m.adoptSession(s)

	case "/continue":
		s, err := session.Latest()
		if err != nil {
			m.appendLine(errStyle.Render("  " + err.Error()))
			break
		}
		if s == nil {
			m.appendLine(warnStyle.Render("  no saved sessions yet"))
			break
		}
		m.saveSession()
		m.lines = nil
		m.adoptSession(s)

	case "/branch":
		m.saveSession()
		oldID := m.sess.ID
		b := session.Branch(m.sess)
		if err := session.Save(b); err != nil {
			m.appendLine(errStyle.Render("  branch failed: " + err.Error()))
			break
		}
		m.lines = nil
		m.adoptSession(b)
		m.appendLine(dimStyle.Render("  branched from " + oldID))

	case "/tree":
		m.showTree()

	case "/rename":
		if len(args) == 0 {
			if m.sess.Name == "" {
				m.appendLine(dimStyle.Render("  session " + m.sess.ID + " has no name (usage: /rename <name>)"))
			} else {
				m.appendLine(dimStyle.Render("  session name: " + m.sess.Name))
			}
			break
		}
		m.sess.Name = strings.Join(args, " ")
		if err := session.Save(m.sess); err != nil {
			m.appendLine(errStyle.Render("  rename failed: " + err.Error()))
			break
		}
		m.appendLine(okStyle.Render("  renamed to: " + m.sess.Name))

	case "/help":
		for _, c := range slashCommands {
			m.appendLine(toolStyle.Render(c.name) + dimStyle.Render("  "+c.desc))
		}

	case "/status":
		cfg, cfgErr := config.Load()
		hookCount, mcpCount := 0, 0
		if cfgErr == nil {
			for _, hs := range cfg.Hooks {
				hookCount += len(hs)
			}
			mcpCount = len(cfg.MCPServers)
		}
		m.appendLine(titleStyle.Render("◈ takumi ") + dimStyle.Render(version))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  provider: %s", m.providerName)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  model:    %s", m.modelName)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  mode:     %s", m.pol.Mode)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  tools:    %d registered", len(m.agent.ToolDefinitions()))))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  hooks:    %d configured", hookCount)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  mcp:      %d servers", mcpCount)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  workdir:  %s", m.agent.Workdir())))
		if m.goal != "" {
			m.appendLine(dimStyle.Render(fmt.Sprintf("  goal:     %s", m.goal)))
		}

	case "/version":
		m.appendLine(dimStyle.Render("  takumi " + version))

	case "/usage":
		m.appendLine(dimStyle.Render(fmt.Sprintf("  tokens: %d in / %d out", m.totalIn, m.totalOut)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  turns:  %d", m.turns)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  tool calls: %d", m.toolCalls)))

	case "/context":
		// Rough token estimate: ~4 chars per token.
		total := estimateTokens(m.history)
		// Assume a 200k context window for the bar (model-agnostic estimate).
		const window = 200000
		pct := 0
		if window > 0 {
			pct = total * 100 / window
		}
		bar := contextBar(pct, 30)
		m.appendLine(dimStyle.Render(fmt.Sprintf("  %d messages · ~%d tokens", len(m.history), total)))
		m.appendLine("  " + bar + dimStyle.Render(fmt.Sprintf(" %d%% of ~%dk", pct, window/1000)))

	case "/model":
		if len(args) == 0 {
			m.appendLine(dimStyle.Render("  " + m.modelName + "  (via " + m.providerName + ")"))
			m.appendLine(dimStyle.Render("  usage: /model <name> to switch"))
		} else {
			m.switchModel(args[0])
		}

	case "/plan":
		if m.pol.Mode == policy.ModePlan {
			m.pol.Mode = policy.ModeAuto
			m.appendLine(okStyle.Render("  exited plan mode"))
		} else {
			m.pol.Mode = policy.ModePlan
			m.appendLine(warnStyle.Render("  entered plan mode — tools are read-only, edits need approval"))
		}

	case "/effort":
		if len(args) == 0 {
			m.appendLine(dimStyle.Render(fmt.Sprintf("  max turns: %d  (usage: /effort low|medium|high)", m.agent.MaxTurns())))
			break
		}
		var turns int
		switch strings.ToLower(args[0]) {
		case "low":
			turns = 10
		case "medium":
			turns = 25
		case "high":
			turns = 50
		default:
			m.appendLine(errStyle.Render("  usage: /effort low|medium|high"))
			break
		}
		if turns > 0 {
			m.agent.SetMaxTurns(turns)
			m.appendLine(okStyle.Render(fmt.Sprintf("  effort %s: max turns = %d", strings.ToLower(args[0]), turns)))
		}

	case "/brief":
		if !m.brief {
			m.agent.SetSystemExtra("Be brief. Give concise answers with minimal explanation unless asked for detail.")
			m.brief = true
			m.appendLine(okStyle.Render("  brief mode on"))
		} else {
			m.brief = false
			m.appendLine(dimStyle.Render("  brief mode off (system prompt keeps the earlier note for this session)"))
		}

	case "/focus":
		m.focusMode = !m.focusMode
		if m.focusMode {
			m.appendLine(okStyle.Render("  focus view on: prompts and responses only"))
		} else {
			m.appendLine(dimStyle.Render("  focus view off"))
		}

	case "/permissions":
		m.appendLine(dimStyle.Render("  mode: " + string(m.pol.Mode)))
		if len(m.pol.Sticky) == 0 {
			m.appendLine(dimStyle.Render("  no sticky rules"))
		}
		for k, v := range m.pol.Sticky {
			m.appendLine(dimStyle.Render(fmt.Sprintf("  %s -> %v", k, v)))
		}

	case "/config":
		cfg, err := config.Load()
		dir, _ := config.Dir()
		m.appendLine(dimStyle.Render("  file: " + dir + "/config.yaml"))
		if err != nil {
			m.appendLine(errStyle.Render("  error loading config: " + err.Error()))
			break
		}
		m.appendLine(dimStyle.Render("  default_provider: " + cfg.DefaultProvider))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  mode: %s · max_turns: %d", cfg.Mode, cfg.MaxTurns)))
		for _, pc := range cfg.Providers {
			key := "(set)"
			if pc.APIKey == "" {
				key = "(missing)"
			}
			m.appendLine(dimStyle.Render(fmt.Sprintf("  provider %s: model=%s key=%s", pc.Name, pc.Model, key)))
		}

	case "/hooks":
		cfg, err := config.Load()
		if err != nil {
			m.appendLine(errStyle.Render("  error loading config: " + err.Error()))
			break
		}
		total := 0
		for name, hs := range cfg.Hooks {
			for _, h := range hs {
				total++
				m.appendLine(toolStyle.Render("  "+name) + dimStyle.Render(" → "+shortenArgs(h.Command)))
			}
		}
		if total == 0 {
			m.appendLine(dimStyle.Render("  no hooks configured (see hooks: in config.yaml)"))
		}

	case "/skills":
		m.listSkills()
	case "/mcp":
		cfg, err := config.Load()
		if err != nil {
			m.appendLine(errStyle.Render("  error loading config: " + err.Error()))
			break
		}
		if len(cfg.MCPServers) == 0 {
			m.appendLine(dimStyle.Render("  no MCP servers configured (see mcp_servers: in config.yaml)"))
			break
		}
		for name, sc := range cfg.MCPServers {
			m.appendLine(toolStyle.Render("  "+name) + dimStyle.Render(" → "+sc.Command+" "+strings.Join(sc.Args, " ")))
		}

	case "/memory":
		path := filepath.Join(m.agent.Workdir(), "AGENTS.md")
		data, err := os.ReadFile(path)
		if err != nil {
			m.appendLine(dimStyle.Render("  no AGENTS.md in " + m.agent.Workdir()))
			m.appendLine(dimStyle.Render("  run /init to scaffold one"))
			break
		}
		m.appendLine(toolStyle.Render("  AGENTS.md:"))
		lines := strings.Split(string(data), "\n")
		for i, l := range lines {
			if i >= 40 {
				m.appendLine(dimStyle.Render(fmt.Sprintf("  … (%d more lines)", len(lines)-40)))
				break
			}
			m.appendLine(dimStyle.Render("  " + l))
		}

	case "/theme":
		idx := 0
		for i, th := range themes {
			if th.name == m.themeName {
				idx = i
			}
		}
		next := themes[(idx+1)%len(themes)].name
		m.themeName = setTheme(next)
		m.appendLine(okStyle.Render("  theme: " + m.themeName))

	case "/init":
		path := filepath.Join(m.agent.Workdir(), "AGENTS.md")
		if _, err := os.Stat(path); err == nil {
			m.appendLine(warnStyle.Render("  AGENTS.md already exists — not overwriting"))
			break
		}
		if err := os.WriteFile(path, []byte(agentsMdScaffold()), 0644); err != nil {
			m.appendLine(errStyle.Render("  failed to write AGENTS.md: " + err.Error()))
			break
		}
		m.appendLine(okStyle.Render("  wrote " + path))

	case "/doctor":
		m.runDoctor()

	case "/cd":
		if len(args) == 0 {
			m.appendLine(dimStyle.Render("  workdir: " + m.agent.Workdir()))
			m.appendLine(dimStyle.Render("  usage: /cd <directory>"))
			break
		}
		abs, err := filepath.Abs(args[0])
		if err != nil {
			m.appendLine(errStyle.Render("  bad path: " + err.Error()))
			break
		}
		fi, err := os.Stat(abs)
		if err != nil || !fi.IsDir() {
			m.appendLine(errStyle.Render("  not a directory: " + abs))
			break
		}
		m.agent.SetWorkdir(abs)
		m.appendLine(okStyle.Render("  workdir: " + abs))

	case "/add-dir":
		if len(args) == 0 {
			if len(m.extraDirs) == 0 {
				m.appendLine(dimStyle.Render("  no extra directories"))
			}
			for _, d := range m.extraDirs {
				m.appendLine(dimStyle.Render("  " + d))
			}
			break
		}
		abs, err := filepath.Abs(args[0])
		if err != nil {
			m.appendLine(errStyle.Render("  bad path: " + err.Error()))
			break
		}
		fi, err := os.Stat(abs)
		if err != nil || !fi.IsDir() {
			m.appendLine(errStyle.Render("  not a directory: " + abs))
			break
		}
		m.extraDirs = append(m.extraDirs, abs)
		m.appendLine(okStyle.Render("  added: " + abs))

	case "/copy":
		text := m.lastAssistantText()
		if text == "" {
			m.appendLine(warnStyle.Render("  nothing to copy yet"))
			break
		}
		if err := copyToClipboard(text); err != nil {
			m.appendLine(warnStyle.Render("  clipboard unavailable (" + err.Error() + ") — here it is:"))
			m.appendLine(dimStyle.Render("  " + firstLine(text, 200)))
			break
		}
		m.appendLine(okStyle.Render("  copied last response to clipboard"))

	case "/goal":
		if len(args) == 0 {
			if m.goal == "" {
				m.appendLine(dimStyle.Render("  no goal set (usage: /goal <text>)"))
			} else {
				m.appendLine(dimStyle.Render("  goal: " + m.goal))
			}
			break
		}
		m.goal = strings.Join(args, " ")
		m.appendLine(okStyle.Render("  goal: " + m.goal))

	case "/export":
		m.exportTranscript(args)

	case "/compact":
		if cmd := m.startSummarize(false); cmd != nil {
			m.appendLine(dimStyle.Render("  compacting conversation…"))
			m.syncViewport()
			return false, cmd
		}

	case "/recap":
		if cmd := m.startSummarize(true); cmd != nil {
			m.appendLine(dimStyle.Render("  generating recap…"))
			m.syncViewport()
			return false, cmd
		}

	case "/import":
		m.importSession(args)

	case "/insights":
		m.showInsights()

	case "/login":
		m.loginProvider(args)

	case "/logout":
		m.logoutProvider(args)

	case "/keybindings":
		m.appendLine(toolStyle.Render("  keyboard shortcuts (wired in this TUI):"))
		m.appendLine(dimStyle.Render("  ctrl+c     interrupt the agent · quit when idle"))
		m.appendLine(dimStyle.Render("  enter      send message · answer the approval prompt"))
		m.appendLine(dimStyle.Render("  up/down    scroll the transcript"))
		m.appendLine(dimStyle.Render("  pgup/pgdn  scroll the transcript faster"))
		m.appendLine(dimStyle.Render("  (input is a multiline textarea; approval answers: y/n/a/d or 1/2/3)"))

	case "/autocompact":
		if len(args) == 0 {
			if m.autocompactTokens <= 0 {
				m.appendLine(dimStyle.Render("  autocompact: off  (usage: /autocompact <tokens>)"))
			} else {
				m.appendLine(dimStyle.Render(fmt.Sprintf("  autocompact: %d tokens", m.autocompactTokens)))
			}
			break
		}
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 0 {
			m.appendLine(errStyle.Render("  usage: /autocompact <tokens>  (0 = off)"))
			break
		}
		m.autocompactTokens = n
		if n == 0 {
			m.appendLine(dimStyle.Render("  autocompact: off"))
		} else {
			m.appendLine(okStyle.Render(fmt.Sprintf("  autocompact: on at ~%d tokens", n)))
		}

	case "/compaction":
		if len(args) == 0 {
			m.appendLine(dimStyle.Render(fmt.Sprintf("  keep recent:  ~%d tokens kept verbatim", m.keepRecentTokens)))
			m.appendLine(dimStyle.Render(fmt.Sprintf("  reserve:      ~%d tokens headroom", m.reserveTokens)))
			m.appendLine(dimStyle.Render(fmt.Sprintf("  window:       ~%d tokens", m.contextWindow)))
			m.appendLine(dimStyle.Render("  usage: /compaction keep <n> | reserve <n> | window <n>"))
			break
		}
		if len(args) != 2 {
			m.appendLine(errStyle.Render("  usage: /compaction keep <n> | reserve <n> | window <n>"))
			break
		}
		n, err := strconv.Atoi(args[1])
		if err != nil || n <= 0 {
			m.appendLine(errStyle.Render("  n must be a positive integer"))
			break
		}
		switch args[0] {
		case "keep":
			m.keepRecentTokens = n
		case "reserve":
			m.reserveTokens = n
		case "window":
			m.contextWindow = n
		default:
			m.appendLine(errStyle.Render("  usage: /compaction keep <n> | reserve <n> | window <n>"))
			break
		}
		m.appendLine(okStyle.Render(fmt.Sprintf("  compaction: %s = %d", args[0], n)))

	case "/vim":
		m.vimMode = !m.vimMode
		if m.vimMode {
			m.appendLine(okStyle.Render("  vim mode on  (shown as [vim] in the header)"))
		} else {
			m.appendLine(dimStyle.Render("  vim mode off"))
		}
		m.saveSession()

	case "/session":
		m.appendLine(titleStyle.Render("◈ session"))
		id := m.sess.ID
		if m.sess.Name != "" {
			id = m.sess.Name + " (" + m.sess.ID + ")"
		}
		m.appendLine(dimStyle.Render("  id:       " + id))
		m.appendLine(dimStyle.Render("  created:  " + m.sess.CreatedAt.Format("2006-01-02 15:04:05")))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  messages: %d", len(m.history))))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  tokens:   %d in / %d out", m.totalIn, m.totalOut)))
		m.appendLine(dimStyle.Render(fmt.Sprintf("  turns:    %d · tool calls: %d", m.turns, m.toolCalls)))
		m.appendLine(dimStyle.Render("  model:    " + m.modelName + " (via " + m.providerName + ")"))
		if m.goal != "" {
			m.appendLine(dimStyle.Render("  goal:     " + m.goal))
		}

	case "/skill-doctor":
		m.skillDoctor()

	case "/bug", "/feedback":
		m.saveFeedback(name, args)

	default:
		m.appendLine(errStyle.Render("unknown command: " + name + " (try /help)"))
	}
	m.syncViewport()
	return false, nil
}

// saveSession persists the current conversation to disk.
// Pristine sessions (no messages, no activity) are skipped so /resume
// and /clear don't litter the session dir with empty files.
// Failures are shown but never break the session.
func (m *Model) saveSession() {
	if m.sess == nil {
		return
	}
	if len(m.history) == 0 && m.totalIn == 0 && m.turns == 0 && m.sess.Name == "" {
		return
	}
	m.sess.Messages = append([]providers.Message{}, m.history...)
	m.sess.TotalIn = m.totalIn
	m.sess.TotalOut = m.totalOut
	m.sess.Turns = m.turns
	m.sess.ToolCalls = m.toolCalls
	m.sess.Model = m.modelName
	m.sess.Provider = m.providerName
	m.sess.VimMode = m.vimMode
	m.sess.ToolUse = session.CopyToolUse(m.toolUse)
	if err := session.Save(m.sess); err != nil {
		m.appendLine(dimStyle.Render("  (session autosave failed: " + err.Error() + ")"))
	}
}

// adoptSession loads a persisted session into the current TUI.
func (m *Model) adoptSession(s *session.Session) {
	m.sess = s
	m.history = append([]providers.Message{}, s.Messages...)
	m.totalIn, m.totalOut = s.TotalIn, s.TotalOut
	m.turns, m.toolCalls = s.Turns, s.ToolCalls
	m.vimMode = s.VimMode
	m.toolUse = session.CopyToolUse(s.ToolUse)
	if m.toolUse == nil {
		m.toolUse = map[string]int{}
	}
	if m.skillUses == nil {
		m.skillUses = map[string]int{}
	}
	if s.Model != "" && s.Model != m.modelName {
		m.switchModel(s.Model)
	}
	title := s.ID
	if s.Name != "" {
		title = s.Name + " (" + s.ID + ")"
	}
	m.appendLine(okStyle.Render("  resumed session " + title))
	m.appendLine(dimStyle.Render(fmt.Sprintf("  %d messages · %d in / %d out tokens · %d turns",
		len(s.Messages), s.TotalIn, s.TotalOut, s.Turns)))
}

// listSessions prints saved sessions, most recent first.
func (m *Model) listSessions() {
	metas, err := session.List()
	if err != nil {
		m.appendLine(errStyle.Render("  " + err.Error()))
		return
	}
	if len(metas) == 0 {
		m.appendLine(dimStyle.Render("  no saved sessions yet"))
		return
	}
	m.appendLine(toolStyle.Render("  saved sessions:"))
	for _, meta := range metas {
		title := meta.ID
		if meta.Name != "" {
			title = meta.Name + " (" + meta.ID + ")"
		}
		cur := ""
		if m.sess != nil && meta.ID == m.sess.ID {
			cur = okStyle.Render(" ● current")
		}
		m.appendLine(dimStyle.Render(fmt.Sprintf("  %s · %s · %d msgs · %s%s",
			title,
			meta.UpdatedAt.Format("2006-01-02 15:04"),
			meta.Messages,
			meta.Preview,
			cur,
		)))
	}
	m.appendLine(dimStyle.Render("  usage: /resume <id>"))
}

// syncViewport refreshes the viewport after appending lines.
func (m *Model) syncViewport() {
	m.viewport.SetContent(strings.Join(m.lines, "\n"))
	m.viewport.GotoBottom()
}

// contextBar renders a 0-100% usage bar.
func contextBar(pct, width int) string {
	if pct > 100 {
		pct = 100
	}
	filled := pct * width / 100
	bar := strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
	if pct >= 90 {
		return errStyle.Render(bar)
	}
	if pct >= 70 {
		return warnStyle.Render(bar)
	}
	return okStyle.Render(bar)
}

// switchModel rebuilds the provider with a new model for subsequent turns.
func (m *Model) switchModel(model string) {
	if m.newProvider == nil {
		m.appendLine(errStyle.Render("  cannot switch models in this session"))
		return
	}
	p := m.newProvider(model)
	if p == nil {
		m.appendLine(errStyle.Render("  unknown provider/model: " + model))
		return
	}
	m.agent.SetProvider(p)
	m.modelName = model
	m.status = fmt.Sprintf("takumi · %s · %s", m.providerName, m.modelName)
	m.appendLine(okStyle.Render("  model: " + model))
}

// lastAssistantText returns the most recent non-empty assistant message.
func (m *Model) lastAssistantText() string {
	for i := len(m.history) - 1; i >= 0; i-- {
		msg := m.history[i]
		if msg.Role == providers.RoleAssistant && strings.TrimSpace(msg.Content) != "" {
			return msg.Content
		}
	}
	return ""
}

// copyToClipboard writes text to the system clipboard via pbcopy/xclip/xsel.
func copyToClipboard(s string) error {
	type tool struct {
		name string
		args []string
	}
	for _, t := range []tool{
		{"pbcopy", nil},
		{"xclip", []string{"-selection", "clipboard"}},
		{"xsel", []string{"--clipboard", "--input"}},
	} {
		path, err := exec.LookPath(t.name)
		if err != nil {
			continue
		}
		c := exec.Command(path, t.args...)
		c.Stdin = strings.NewReader(s)
		if err := c.Run(); err == nil {
			return nil
		}
	}
	return errors.New("no clipboard tool (pbcopy/xclip/xsel) found")
}

// exportTranscript writes the session transcript to a markdown file.
func (m *Model) exportTranscript(args []string) {
	path := ""
	if len(args) > 0 {
		path = args[0]
	} else {
		path = fmt.Sprintf("takumi-transcript-%s.md", time.Now().Format("20060102-150405"))
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(m.agent.Workdir(), path)
	}
	var sb strings.Builder
	sb.WriteString("# Takumi transcript\n\n")
	sb.WriteString(fmt.Sprintf("Model: %s · Provider: %s · %s\n\n",
		m.modelName, m.providerName, time.Now().Format(time.RFC3339)))
	for _, msg := range m.history {
		switch msg.Role {
		case providers.RoleUser:
			sb.WriteString("## You\n\n" + msg.Content + "\n\n")
		case providers.RoleAssistant:
			sb.WriteString("## Takumi\n\n" + msg.Content + "\n\n")
		case providers.RoleTool:
			sb.WriteString("### tool result\n\n```\n" + msg.Content + "\n```\n\n")
		}
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0644); err != nil {
		m.appendLine(errStyle.Render("  export failed: " + err.Error()))
		return
	}
	m.appendLine(okStyle.Render(fmt.Sprintf("  exported %d messages to %s", len(m.history), path)))
}

// startSummarize kicks off an async summarization for /compact and /recap.
// It returns a tea.Cmd that delivers summarizeFinishedMsg, or nil if it
// refused to start.
func (m *Model) startSummarize(recapOnly bool) tea.Cmd {
	if m.running {
		m.appendLine(warnStyle.Render("  wait for the current run to finish first"))
		return nil
	}
	if len(m.history) == 0 {
		m.appendLine(warnStyle.Render("  nothing to summarize yet"))
		return nil
	}
	prompt := "Summarize this conversation so far in a few paragraphs: what was asked, what was done, key decisions and file changes, and what remains. Do not use any tools — just write the summary."
	if recapOnly {
		prompt = "Reply with exactly one sentence recapping this conversation so far. Do not use any tools."
	}
	// Compaction cut-point (Pi pattern): only summarize messages before
	// the cut; recent ones are kept verbatim.
	history := m.history
	m.compactCut = 0
	m.compactKept = nil
	if !recapOnly {
		cut := compact.FindCutPoint(m.history, m.keepRecentTokens)
		if cut == 0 && len(m.history) > 1 {
			// Explicit /compact on a short history: summarize everything
			// except the final turn, snapped to a user boundary.
			cut = len(m.history) - 1
			for cut > 0 && m.history[cut].Role != providers.RoleUser {
				cut--
			}
		}
		m.compactCut = cut
		if cut > 0 {
			m.compactKept = append([]providers.Message{}, m.history[cut:]...)
			history = m.history[:cut]
		}
	}
	msgs := append(append([]providers.Message{}, history...),
		providers.Message{Role: providers.RoleUser, Content: prompt})
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	m.cancel = cancel
	m.running = true
	agent := m.agent
	done := make(chan summarizeFinishedMsg, 1)
	go func() {
		defer cancel()
		var final string
		_, err := agent.Run(ctx, msgs, func(e core.Event) {
			if e.Type == core.EventDone {
				final = e.Final
			}
		})
		done <- summarizeFinishedMsg{summary: strings.TrimSpace(final), recapOnly: recapOnly, err: err}
	}()
	return func() tea.Msg { return <-done }
}

// runDoctor performs real health checks.
func (m *Model) runDoctor() {
	ok := true
	// 1. Config readable.
	if _, err := config.Load(); err != nil {
		m.appendLine(errStyle.Render("  ✘ config: " + err.Error()))
		ok = false
	} else {
		m.appendLine(okStyle.Render("  ✔ config readable"))
	}
	// 2. Workdir exists and is writable.
	wd := m.agent.Workdir()
	f, err := os.CreateTemp(wd, ".takumi-doctor-*")
	if err != nil {
		m.appendLine(errStyle.Render("  ✘ workdir not writable: " + wd))
		ok = false
	} else {
		f.Close()
		os.Remove(f.Name())
		m.appendLine(okStyle.Render("  ✔ workdir writable: " + wd))
	}
	// 3. Provider endpoint reachable (TCP dial to the base URL host).
	cfg, _ := config.Load()
	reachable, detail := checkProviderReachable(cfg, m.providerName)
	if reachable {
		m.appendLine(okStyle.Render("  ✔ provider reachable: " + detail))
	} else {
		m.appendLine(errStyle.Render("  ✘ provider unreachable: " + detail))
		ok = false
	}
	if ok {
		m.appendLine(dimStyle.Render("  all checks passed"))
	}
}

// checkProviderReachable dials the provider's base URL host.
func checkProviderReachable(cfg *config.Config, providerName string) (bool, string) {
	if cfg == nil {
		return false, "no config"
	}
	pc := cfg.Provider(providerName)
	if pc == nil || pc.BaseURL == "" {
		return false, "no base URL for " + providerName
	}
	u, err := url.Parse(pc.BaseURL)
	if err != nil {
		return false, err.Error()
	}
	host := u.Host
	if _, _, err := net.SplitHostPort(host); err != nil {
		if u.Scheme == "https" {
			host = net.JoinHostPort(host, "443")
		} else {
			host = net.JoinHostPort(host, "80")
		}
	}
	conn, err := net.DialTimeout("tcp", host, 5*time.Second)
	if err != nil {
		return false, host + ": " + err.Error()
	}
	conn.Close()
	return true, u.Host
}

// agentsMdScaffold returns the starter AGENTS.md content for /init.
func agentsMdScaffold() string {
	return `# AGENTS.md — project instructions for Takumi

## Build & test
- Build: ` + "`go build ./...`" + `
- Test: ` + "`go test ./...`" + `

## Conventions
- Keep changes minimal and focused.
- Run tests before claiming done.

## Notes
- (Add project-specific instructions here.)
`
}

// waitEventCmd blocks until the next agent event arrives.
func waitEventCmd(ch chan core.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return agentFinishedMsg{}
		}
		return agentEventMsg{event: e}
	}
}

// waitFinishCmd blocks until the agent goroutine reports completion.
func waitFinishCmd(ch chan agentFinishedMsg) tea.Cmd {
	return func() tea.Msg {
		return <-ch
	}
}

// waitApprovalCmd blocks until the agent requests approval for a tool call.
func waitApprovalCmd(ch chan *approvalReq) tea.Cmd {
	return func() tea.Msg {
		req, ok := <-ch
		if !ok {
			return nil
		}
		return approvalMsg{req: req}
	}
}

// answerApproval resolves the pending approval from a y/n/a/d answer.
func (m *Model) answerApproval(text string) {
	req := m.pendingAppr
	if req == nil {
		return
	}
	m.pendingAppr = nil
	var r approvalResp
	switch text {
	case "y", "yes", "1":
		r = approvalResp{allow: true}
	case "a", "always", "2":
		r = approvalResp{allow: true, sticky: true}
		m.appendLine(dimStyle.Render("  remembered: always allow " + req.toolName))
	case "d", "deny":
		r = approvalResp{allow: false, sticky: true}
		m.appendLine(dimStyle.Render("  remembered: always deny " + req.toolName))
	default: // "n", "no", "3", empty, anything else
		r = approvalResp{allow: false}
	}
	if r.allow {
		m.appendLine(dimStyle.Render("  approved"))
	} else if !r.sticky {
		m.appendLine(dimStyle.Render("  denied"))
	}
	select {
	case req.resp <- r:
	default:
	}
	// Keep listening for further approval requests while the agent runs.
}

func shortenArgs(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 100 {
		return s[:100] + "…"
	}
	return s
}

func firstLine(s string, n int) string {
	if i := strings.Index(s, "\n"); i >= 0 {
		s = s[:i] + " …"
	}
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func isCancel(err error) bool {
	return err != nil && (err == context.Canceled || strings.Contains(err.Error(), "canceled"))
}

// toolCardTitle gives file tools Claude Code style card titles.
func toolCardTitle(name string) string {
	switch name {
	case "read":
		return "Read file"
	case "write":
		return "Write file"
	case "edit":
		return "Edit file"
	case "bash":
		return "Bash"
	case "grep":
		return "Search"
	case "glob":
		return "Glob"
	case "tool_search":
		return "Tool search"
	default:
		return name
	}
}

// renderWelcome draws the session-start box (Claude Code pattern).
func renderWelcome(provider, model string) string {
	var sb strings.Builder
	// Gradient ASCII logo (Hermes pattern): TAKUMI in block letters,
	// per-line gradient gold → amber → bronze → muted.
	logo := []string{
		"████████╗ █████╗ ██╗  ██╗██╗   ██╗███╗   ███╗██╗",
		"╚══██╔══╝██╔══██╗██║ ██╔╝██║   ██║████╗ ████║██║",
		"   ██║   ███████║█████╔╝ ██║   ██║██╔████╔██║██║",
		"   ██║   ██╔══██║██╔═██╗ ██║   ██║██║╚██╔╝██║██║",
		"   ██║   ██║  ██║██║  ██╗╚██████╔╝██║ ╚═╝ ██║██║",
		"   ╚═╝   ╚═╝  ╚═╝╚═╝  ╚═╝ ╚═════╝ ╚═╝     ╚═╝╚═╝",
	}
	gradients := []lipgloss.Style{goldStyle, brandStyle, bronzeStyle, bronzeStyle, dimStyle, dimStyle}
	for i, line := range logo {
		st := gradients[i%len(gradients)]
		sb.WriteString("  " + st.Render(line) + "\n")
	}
	sb.WriteString("\n")
	sb.WriteString(dimStyle.Render("  "+provider+" · "+model) + "\n")
	sb.WriteString(dimStyle.Render("  Type your message or /help for commands.") + "\n")
	return sb.String()
}

// pickSpinnerVerb returns a random whimsical gerund.
func pickSpinnerVerb() string {
	return spinnerVerbs[rand.Intn(len(spinnerVerbs))]
}

// pickKaomoji returns a random kaomoji face (Hermes pattern).
func pickKaomoji() string {
	return kaomojiFaces[rand.Intn(len(kaomojiFaces))]
}

// loadSkills returns user + project skills (same sources main.go injects
// into the agent's system prompt).
func (m *Model) loadSkills() []*skills.Skill {
	home, _ := os.UserHomeDir()
	return skills.Load(filepath.Join(home, ".takumi", "skills"),
		filepath.Join(m.agent.Workdir(), ".takumi", "skills"))
}

// listSkills shows loaded skills.
func (m *Model) listSkills() {
	sk := m.loadSkills()
	if len(sk) == 0 {
		m.appendLine(dimStyle.Render("  no skills installed (add SKILL.md under ~/.takumi/skills/<name>/)"))
		return
	}
	for _, s := range sk {
		m.appendLine(toolStyle.Render("  "+s.Name) + dimStyle.Render("  "+s.Description))
	}
}

// estimateTokens is the shared ~4-chars-per-token heuristic used by
// /context and the /autocompact check.
// estimateTokens delegates to the shared compaction estimator
// (4 chars ≈ 1 token, tool calls included).
func estimateTokens(msgs []providers.Message) int {
	return compact.EstimateTokens(msgs)
}

// importSession loads a session JSON file (as written by session.Save,
// e.g. ~/.takumi/sessions/<id>.json) and adopts it as the current session.
func (m *Model) importSession(args []string) {
	if len(args) == 0 {
		m.appendLine(dimStyle.Render("  usage: /import <session-json-file>"))
		m.appendLine(dimStyle.Render("  (session files live in ~/.takumi/sessions/)"))
		return
	}
	p := args[0]
	if !filepath.IsAbs(p) {
		p = filepath.Join(m.agent.Workdir(), p)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		m.appendLine(errStyle.Render("  cannot read file: " + err.Error()))
		return
	}
	var s session.Session
	if err := json.Unmarshal(data, &s); err != nil {
		m.appendLine(errStyle.Render("  not a valid session file: " + err.Error()))
		return
	}
	if s.ID == "" || s.Messages == nil {
		m.appendLine(errStyle.Render("  not a valid session file: missing id/messages"))
		return
	}
	m.saveSession()
	m.lines = nil
	m.adoptSession(&s)
	// Persist under its own id so /resume sees it.
	if err := session.Save(m.sess); err != nil {
		m.appendLine(warnStyle.Render("  imported, but could not save: " + err.Error()))
	}
}

// showInsights aggregates analytics across every saved session.
func (m *Model) showInsights() {
	metas, err := session.List()
	if err != nil {
		m.appendLine(errStyle.Render("  " + err.Error()))
		return
	}
	if len(metas) == 0 {
		m.appendLine(dimStyle.Render("  no saved sessions yet"))
		return
	}
	var totalIn, totalOut, totalTurns, totalCalls int
	toolAgg := map[string]int{}
	modelAgg := map[string]int{}
	for _, meta := range metas {
		s, err := session.Load(meta.ID)
		if err != nil {
			continue
		}
		totalIn += s.TotalIn
		totalOut += s.TotalOut
		totalTurns += s.Turns
		totalCalls += s.ToolCalls
		if s.Model != "" {
			modelAgg[s.Model]++
		}
		for tool, n := range s.ToolUse {
			toolAgg[tool] += n
		}
	}
	m.appendLine(titleStyle.Render("◈ insights"))
	m.appendLine(dimStyle.Render(fmt.Sprintf("  sessions:   %d", len(metas))))
	m.appendLine(dimStyle.Render(fmt.Sprintf("  tokens:     %d in / %d out", totalIn, totalOut)))
	m.appendLine(dimStyle.Render(fmt.Sprintf("  turns:      %d (avg %.1f/session)", totalTurns, float64(totalTurns)/float64(len(metas)))))
	m.appendLine(dimStyle.Render(fmt.Sprintf("  tool calls: %d", totalCalls)))
	// Top tools.
	type kv struct {
		k string
		v int
	}
	var tools []kv
	for k, v := range toolAgg {
		tools = append(tools, kv{k, v})
	}
	sort.Slice(tools, func(i, j int) bool { return tools[i].v > tools[j].v })
	if len(tools) == 0 {
		m.appendLine(dimStyle.Render("  top tools:  (per-tool counts not recorded in older sessions)"))
	} else {
		m.appendLine(dimStyle.Render("  top tools:"))
		for i, t := range tools {
			if i >= 5 {
				break
			}
			m.appendLine(dimStyle.Render(fmt.Sprintf("    %s × %d", t.k, t.v)))
		}
	}
	// Models used.
	if len(modelAgg) > 0 {
		var models []kv
		for k, v := range modelAgg {
			models = append(models, kv{k, v})
		}
		sort.Slice(models, func(i, j int) bool { return models[i].v > models[j].v })
		m.appendLine(dimStyle.Render("  models:"))
		for i, mod := range models {
			if i >= 5 {
				break
			}
			m.appendLine(dimStyle.Render(fmt.Sprintf("    %s × %d sessions", mod.k, mod.v)))
		}
	}
}

// loginProvider saves a provider API key into config.yaml (0600),
// editing only the provider's api_key so ${ENV_VAR} references elsewhere
// are preserved byte-for-byte.
func (m *Model) loginProvider(args []string) {
	if len(args) == 0 {
		m.appendLine(dimStyle.Render("  usage: /login <provider> <api-key>"))
		m.appendLine(dimStyle.Render("  (or set <PROVIDER>_API_KEY in your environment instead)"))
		return
	}
	prov := args[0]
	if len(args) < 2 {
		m.appendLine(dimStyle.Render("  usage: /login <provider> <api-key>"))
		m.appendLine(dimStyle.Render("  paste the key as the second argument"))
		return
	}
	key := args[1]
	if err := setProviderAPIKey(prov, key); err != nil {
		m.appendLine(errStyle.Render("  login failed: " + err.Error()))
		return
	}
	m.appendLine(okStyle.Render("  saved API key for " + prov + " (config.yaml, 0600)"))
	m.appendLine(dimStyle.Render("  takes effect for new sessions; restart the TUI or /model to pick it up"))
}

// logoutProvider removes a saved provider API key from config.yaml.
func (m *Model) logoutProvider(args []string) {
	prov := ""
	if len(args) > 0 {
		prov = args[0]
	} else {
		m.appendLine(dimStyle.Render("  usage: /logout <provider>"))
		return
	}
	if err := setProviderAPIKey(prov, ""); err != nil {
		m.appendLine(errStyle.Render("  logout failed: " + err.Error()))
		return
	}
	m.appendLine(okStyle.Render("  removed saved API key for " + prov))
}

// setProviderAPIKey edits config.yaml at the YAML-node level so only the
// target provider's api_key changes; ${ENV_VAR} references and comments
// elsewhere in the file are preserved.
func setProviderAPIKey(provider, key string) error {
	dir, err := config.Dir()
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "config.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if len(root.Content) == 0 {
		return fmt.Errorf("empty config")
	}
	doc := root.Content[0] // mapping
	provs := findMapValue(doc, "providers")
	if provs == nil || provs.Kind != yaml.SequenceNode {
		return fmt.Errorf("no providers list in config")
	}
	var target *yaml.Node
	for _, item := range provs.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		if n := findMapValue(item, "name"); n != nil && n.Value == provider {
			target = item
			break
		}
	}
	if target == nil {
		// Add a new provider entry.
		target = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		target.Content = append(target.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "name"},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: provider},
		)
		provs.Content = append(provs.Content, target)
	}
	setMapValue(target, "api_key", key)
	out, err := yaml.Marshal(&root)
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0600)
}

// findMapValue returns the value node for key in a mapping node, or nil.
func findMapValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// setMapValue sets (or adds) key: value in a mapping node.
func setMapValue(mapping *yaml.Node, key, value string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1].Value = value
			return
		}
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value},
	)
}

// skillDoctor lists loaded skills and flags ones never invoked this session.
func (m *Model) skillDoctor() {
	sk := m.loadSkills()
	if len(sk) == 0 {
		m.appendLine(dimStyle.Render("  no skills loaded (add SKILL.md under ~/.takumi/skills/<name>/)"))
		return
	}
	m.appendLine(toolStyle.Render("  skill doctor:"))
	for _, s := range sk {
		n := m.skillUses[s.Name]
		if n == 0 {
			m.appendLine(warnStyle.Render("  " + s.Name + " — never invoked this session"))
		} else {
			m.appendLine(okStyle.Render(fmt.Sprintf("  %s — invoked %dx", s.Name, n)))
		}
		if s.Description != "" {
			m.appendLine(dimStyle.Render("    " + s.Description))
		}
	}
}

// runSkillCommand invokes a skill by name (/skill <name> or /skill:<name>).
// The skill body is injected as a user message and the agent runs it;
// invocations are tracked for /skill-doctor.
func (m *Model) runSkillCommand(name string, args []string) (bool, tea.Cmd) {
	skillName := ""
	rest := args
	if strings.HasPrefix(name, "/skill:") {
		skillName = strings.TrimPrefix(name, "/skill:")
	} else if len(args) > 0 {
		skillName = args[0]
		rest = args[1:]
	}
	if skillName == "" {
		m.appendLine(dimStyle.Render("  usage: /skill <name> [task]  (see /skills)"))
		m.syncViewport()
		return false, nil
	}
	sk := m.findSkill(skillName)
	if sk == nil {
		m.appendLine(errStyle.Render("  no such skill: " + skillName + "  (see /skills)"))
		m.syncViewport()
		return false, nil
	}
	if m.skillUses == nil {
		m.skillUses = map[string]int{}
	}
	m.skillUses[sk.Name]++
	content := "Use the skill '" + sk.Name + "':\n" + sk.Body
	if len(rest) > 0 {
		content += "\n\nTask: " + strings.Join(rest, " ")
	}
	m.appendLine("")
	m.appendLine(userStyle.Render("you: ") + "/skill " + sk.Name)
	m.history = append(m.history, providers.Message{Role: providers.RoleUser, Content: content})
	m.startRun()
	m.syncViewport()
	return false, tea.Batch(waitEventCmd(m.events), waitFinishCmd(m.finished), waitApprovalCmd(m.approvalCh))
}

// findSkill loads skills and returns the one matching name, or nil.
func (m *Model) findSkill(name string) *skills.Skill {
	for _, s := range m.loadSkills() {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// saveFeedback appends a bug report or feedback note to ~/.takumi/feedback.md.
func (m *Model) saveFeedback(cmd string, args []string) {
	if len(args) == 0 {
		m.appendLine(dimStyle.Render("  usage: " + cmd + " <text>"))
		return
	}
	dir, err := config.Dir()
	if err != nil {
		m.appendLine(errStyle.Render("  " + err.Error()))
		return
	}
	path := filepath.Join(dir, "feedback.md")
	kind := strings.TrimPrefix(cmd, "/")
	entry := fmt.Sprintf("## %s — %s\n\n%s\n\n",
		time.Now().Format(time.RFC3339), kind, strings.Join(args, " "))
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		m.appendLine(errStyle.Render("  could not save: " + err.Error()))
		return
	}
	defer f.Close()
	if _, err := f.WriteString(entry); err != nil {
		m.appendLine(errStyle.Render("  could not save: " + err.Error()))
		return
	}
	m.appendLine(okStyle.Render("  saved to ~/.takumi/feedback.md — thank you"))
}

// checkAutocompact triggers /compact automatically when the estimated
// context exceeds the /autocompact threshold. Returns a tea.Cmd when it
// fires, nil otherwise.
func (m *Model) checkAutocompact() tea.Cmd {
	if m.autocompactTokens <= 0 || m.running {
		return nil
	}
	// Safety cap (Pi's reserveTokens): never let the explicit threshold
	// exceed contextWindow - reserve.
	threshold := m.autocompactTokens
	if cap := m.contextWindow - m.reserveTokens; cap > 0 && threshold > cap {
		threshold = cap
	}
	est := estimateTokens(m.history)
	if est < threshold {
		return nil
	}
	m.appendLine(warnStyle.Render(fmt.Sprintf("  autocompact: ~%d tokens over %d threshold — compacting…", est, threshold)))
	return m.startSummarize(false)
}

// showTree renders the session lineage tree (Pi's parentId pattern):
// ancestors root-first, then the current session marked, then descendants.
func (m *Model) showTree() {
	if m.sess == nil {
		m.appendLine(warnStyle.Render("  no active session"))
		return
	}
	rootID := session.RootOf(m.sess.ID)
	root, err := session.BuildTree(rootID)
	if err != nil {
		m.appendLine(errStyle.Render("  tree: " + err.Error()))
		return
	}
	m.appendLine(toolStyle.Render("  session tree:"))
	m.renderTreeNode(root, "", true, m.sess.ID)
}

func (m *Model) renderTreeNode(n *session.TreeNode, prefix string, last bool, currentID string) {
	conn := "└─ "
	if !last {
		conn = "├─ "
	}
	marker := "○ "
	if n.Meta.ID == currentID {
		marker = "● "
	}
	label := n.Meta.ID
	if n.Meta.Name != "" {
		label += " \"" + n.Meta.Name + "\""
	}
	if n.Meta.Preview != "" && n.Meta.Preview != "(empty)" {
		label += " — " + n.Meta.Preview
	}
	if n.Meta.ID == currentID {
		label += "  ← current"
		m.appendLine(toolStyle.Render("  " + prefix + conn + marker + label))
	} else {
		m.appendLine(dimStyle.Render("  " + prefix + conn + marker + label))
	}
	childPrefix := prefix
	if last {
		childPrefix += "   "
	} else {
		childPrefix += "│  "
	}
	for i, c := range n.Children {
		m.renderTreeNode(c, childPrefix, i == len(n.Children)-1, currentID)
	}
}

// lastLine returns the last rendered line ("" when empty).
// Used by the differential renderer as a cheap content-change signal.
func lastLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}
