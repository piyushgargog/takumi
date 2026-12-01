package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"takumi/internal/core"
	"takumi/internal/policy"
	"takumi/internal/providers"
	"takumi/internal/session"
	"takumi/internal/tools"
)

func testModel(t *testing.T) Model {
	agent := core.NewAgent(nil, tools.DefaultRegistry(), &tools.Context{Workdir: t.TempDir()}, "", 5)
	_ = agent
	// nil provider is fine: we never call Run in these tests
	m := New(agent, "anthropic", "test-model")
	m.pol = policy.New("auto") // Run() wires this in production
	m.ready = true
	return m
}

func TestSlashCommands(t *testing.T) {
	m := testModel(t)
	if quit, _ := m.handleCommand("/quit"); !quit {
		t.Error("/quit should return true")
	}
	m2 := testModel(t)
	if quit, _ := m2.handleCommand("/nope"); quit {
		t.Error("unknown command should not quit")
	}
	found := false
	for _, l := range m2.lines {
		if strings.Contains(l, "unknown command") {
			found = true
		}
	}
	if !found {
		t.Error("expected unknown-command message")
	}
	m3 := testModel(t)
	t.Setenv("HOME", t.TempDir()) // isolate session dir
	oldID := m3.sess.ID
	m3.appendLine("x")
	m3.history = append(m3.history, providers.Message{Role: providers.RoleUser, Content: "hi"})
	m3.handleCommand("/clear")
	if m3.sess.ID == oldID {
		t.Error("/clear should start a new session id")
	}
	if len(m3.history) != 0 {
		t.Error("/clear should reset history")
	}
	found = false
	for _, l := range m3.lines {
		if strings.Contains(l, "new session") {
			found = true
		}
	}
	if !found {
		t.Error("/clear should announce the new session")
	}
	// Old session must be on disk.
	if _, err := session.Load(oldID); err != nil {
		t.Errorf("old session not saved: %v", err)
	}
}

func TestSessionResumeContinue(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := testModel(t)
	m.history = append(m.history, providers.Message{Role: providers.RoleUser, Content: "remember me"})
	m.handleCommand("/clear") // saves first session, starts second
	firstID := ""
	metas, _ := session.List()
	if len(metas) != 1 {
		t.Fatalf("expected 1 saved session, got %d", len(metas))
	}
	firstID = metas[0].ID

	// /resume with no args lists.
	m2 := testModel(t)
	m2.handleCommand("/resume")
	found := false
	for _, l := range m2.lines {
		if strings.Contains(l, firstID) {
			found = true
		}
	}
	if !found {
		t.Error("/resume should list the saved session")
	}

	// /resume by prefix loads it.
	m3 := testModel(t)
	m3.handleCommand("/resume " + firstID[:12])
	if len(m3.history) != 1 || m3.history[0].Content != "remember me" {
		t.Errorf("/resume did not restore history: %+v", m3.history)
	}
	if m3.sess.ID != firstID {
		t.Error("/resume did not adopt the session id")
	}

	// /continue loads the most recent.
	m4 := testModel(t)
	m4.handleCommand("/continue")
	if m4.sess.ID != m3.sess.ID {
		t.Error("/continue should load the most recent session")
	}

	// /resume unknown id errors honestly.
	m5 := testModel(t)
	m5.handleCommand("/resume nope-nope")
	found = false
	for _, l := range m5.lines {
		if strings.Contains(l, "no session matching") {
			found = true
		}
	}
	if !found {
		t.Error("expected honest error for unknown session")
	}
}

func TestSessionBranchRename(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := testModel(t)
	m.history = append(m.history, providers.Message{Role: providers.RoleUser, Content: "base"})
	oldID := m.sess.ID

	m.handleCommand("/rename my work")
	if m.sess.Name != "my work" {
		t.Error("/rename did not set name")
	}
	loaded, err := session.Load(oldID)
	if err != nil || loaded.Name != "my work" {
		t.Error("/rename did not persist")
	}

	m.handleCommand("/branch")
	if m.sess.ID == oldID {
		t.Error("/branch should create a new id")
	}
	if len(m.history) != 1 || m.history[0].Content != "base" {
		t.Error("/branch should keep the messages")
	}
	if m.sess.Name != "my work" {
		t.Error("/branch should keep the name")
	}
}

func TestModeCommands(t *testing.T) {
	m := testModel(t)

	// /plan toggles
	m.handleCommand("/plan")
	if m.pol.Mode != policy.ModePlan {
		t.Error("/plan should enter plan mode")
	}
	m.handleCommand("/plan")
	if m.pol.Mode != policy.ModeAuto {
		t.Error("/plan should exit plan mode")
	}

	// /effort sets max turns
	m.handleCommand("/effort high")
	if m.agent.MaxTurns() != 50 {
		t.Errorf("/effort high: maxTurns = %d", m.agent.MaxTurns())
	}
	m.handleCommand("/effort low")
	if m.agent.MaxTurns() != 10 {
		t.Errorf("/effort low: maxTurns = %d", m.agent.MaxTurns())
	}
	m.handleCommand("/effort bogus")
	if m.agent.MaxTurns() != 10 {
		t.Error("/effort bogus should not change turns")
	}

	// /brief toggles
	m.handleCommand("/brief")
	if !m.brief {
		t.Error("/brief should turn on")
	}
	m.handleCommand("/brief")
	if m.brief {
		t.Error("/brief should turn off")
	}

	// /focus toggles
	m.handleCommand("/focus")
	if !m.focusMode {
		t.Error("/focus should turn on")
	}

	// /goal set/show
	m.handleCommand("/goal ship v1")
	if m.goal != "ship v1" {
		t.Error("/goal did not set")
	}

	// /theme cycles
	m.handleCommand("/theme")
	if m.themeName != "light" {
		t.Errorf("/theme should cycle to light, got %s", m.themeName)
	}
	m.handleCommand("/theme")
	if m.themeName != "dark" {
		t.Errorf("/theme should cycle back to dark, got %s", m.themeName)
	}
	setTheme("dark") // restore for other tests

	// /model without provider-switcher shows current
	m.handleCommand("/model")
	found := false
	for _, l := range m.lines {
		if strings.Contains(l, "test-model") {
			found = true
		}
	}
	if !found {
		t.Error("/model should show current model")
	}

	// /model with arg and a provider func actually switches
	m.newProvider = func(model string) providers.Provider {
		return fakeProvider{model: model}
	}
	m.handleCommand("/model gpt-x")
	if m.modelName != "gpt-x" {
		t.Error("/model did not switch")
	}

	// /cd changes workdir
	wd := t.TempDir()
	m.handleCommand("/cd " + wd)
	if m.agent.Workdir() != wd {
		t.Errorf("/cd did not change workdir: %s", m.agent.Workdir())
	}
	m.handleCommand("/cd /nonexistent-dir-xyz")
	if m.agent.Workdir() != wd {
		t.Error("/cd to bad dir should not change workdir")
	}

	// /init writes AGENTS.md
	m.handleCommand("/init")
	data, err := os.ReadFile(filepath.Join(wd, "AGENTS.md"))
	if err != nil || !strings.Contains(string(data), "AGENTS.md") {
		t.Error("/init did not write AGENTS.md")
	}
	// second /init must not overwrite
	m.handleCommand("/init")
	found = false
	for _, l := range m.lines {
		if strings.Contains(l, "already exists") {
			found = true
		}
	}
	if !found {
		t.Error("/init should refuse to overwrite")
	}

	// /memory shows AGENTS.md
	m.handleCommand("/memory")
	found = false
	for _, l := range m.lines {
		if strings.Contains(l, "Build & test") {
			found = true
		}
	}
	if !found {
		t.Error("/memory should show AGENTS.md content")
	}

	// /export writes a transcript
	m.handleCommand("/export")
	found = false
	for _, l := range m.lines {
		if strings.Contains(l, "exported") && strings.Contains(l, "takumi-transcript-") {
			found = true
		}
	}
	if !found {
		t.Error("/export should write a transcript file")
	}

	// /copy with no history warns honestly
	m2 := testModel(t)
	m2.handleCommand("/copy")
	found = false
	for _, l := range m2.lines {
		if strings.Contains(l, "nothing to copy") {
			found = true
		}
	}
	if !found {
		t.Error("/copy with no history should say so")
	}

	// claude-only commands answer honestly
	m.handleCommand("/upgrade")
	found = false
	for _, l := range m.lines {
		if strings.Contains(l, "Claude Code-specific") {
			found = true
		}
	}
	if !found {
		t.Error("/upgrade should be honest about no equivalent")
	}

	// /login with no args shows usage (it's real now, not a stub)
	m2.handleCommand("/login")
	found = false
	for _, l := range m2.lines {
		if strings.Contains(l, "/login <provider>") {
			found = true
		}
	}
	if !found {
		t.Error("/login should show usage")
	}

	// /session shows current session info
	m2.handleCommand("/session")
	found = false
	for _, l := range m2.lines {
		if strings.Contains(l, "messages:") {
			found = true
		}
	}
	if !found {
		t.Error("/session should show session info")
	}

	// /keybindings lists wired shortcuts
	m2.handleCommand("/keybindings")
	found = false
	for _, l := range m2.lines {
		if strings.Contains(l, "Ctrl+C") {
			found = true
		}
	}
	if !found {
		t.Error("/keybindings should list ctrl+c")
	}

	// /autocompact get/set
	m2.handleCommand("/autocompact")
	found = false
	for _, l := range m2.lines {
		if strings.Contains(l, "autocompact: off") {
			found = true
		}
	}
	if !found {
		t.Error("/autocompact should report off by default")
	}
	m2.handleCommand("/autocompact 50000")
	if m2.autocompactTokens != 50000 {
		t.Error("/autocompact should set the threshold")
	}
	m2.handleCommand("/autocompact bad")
	if m2.autocompactTokens != 50000 {
		t.Error("/autocompact should reject non-numeric input")
	}
	m2.handleCommand("/autocompact 0")
	if m2.autocompactTokens != 0 {
		t.Error("/autocompact 0 should disable")
	}

	// /vim toggles
	if m2.vimMode {
		t.Error("vim should default off")
	}
	m2.handleCommand("/vim")
	if !m2.vimMode {
		t.Error("/vim should toggle on")
	}
	m2.handleCommand("/vim")
	if m2.vimMode {
		t.Error("/vim should toggle off")
	}

	// /bug and /feedback append to ~/.takumi/feedback.md
	home := t.TempDir()
	t.Setenv("HOME", home)
	m2.handleCommand("/bug the prompt bar flickers on resize")
	data, err2 := os.ReadFile(filepath.Join(home, ".takumi", "feedback.md"))
	if err2 != nil {
		t.Fatal(err2)
	}
	if !strings.Contains(string(data), "the prompt bar flickers on resize") {
		t.Error("/bug should append to feedback.md")
	}
	m2.handleCommand("/feedback more cowbell")
	data, _ = os.ReadFile(filepath.Join(home, ".takumi", "feedback.md"))
	if !strings.Contains(string(data), "more cowbell") {
		t.Error("/feedback should append to feedback.md")
	}
}

// fakeProvider is a stub providers.Provider for /model tests.
type fakeProvider struct{ model string }

func (f fakeProvider) Name() string { return "fake" }
func (f fakeProvider) Stream(ctx context.Context, req providers.ChatRequest) (<-chan providers.StreamEvent, error) {
	ch := make(chan providers.StreamEvent)
	close(ch)
	return ch, nil
}

func TestHandleAgentEvent(t *testing.T) {
	m := testModel(t)
	m.handleAgentEvent(core.Event{Type: core.EventTextDelta, Text: "hello"})
	if !strings.HasSuffix(lastLine(m.lines), "hello") {
		t.Errorf("text delta not appended: %q", lastLine(m.lines))
	}

	m.handleAgentEvent(core.Event{Type: core.EventToolStart, ToolName: "read", ToolArgs: `{"path":"x"}`})
	m.handleAgentEvent(core.Event{Type: core.EventToolStart, ToolName: "glob", ToolArgs: `{"pattern":"*"}`})
	m.handleAgentEvent(core.Event{Type: core.EventToolResult, ToolName: "glob", Output: "matched files"})
	m.handleAgentEvent(core.Event{Type: core.EventToolResult, ToolName: "read", Output: "file contents"})
	m.handleAgentEvent(core.Event{Type: core.EventTextDelta, Text: "all done"})
	want := []string{"hello", "→ read", "→ glob", "✓ glob", "✓ read", "Takumi", "all done"}
	out := strings.Join(m.lines, "\n")
	for _, item := range want {
		before, after, found := strings.Cut(out, item)
		if !found {
			t.Fatalf("missing %q after %q in %q", item, before, m.lines)
		}
		out = after
	}

	m.running = true
	m.handleAgentEvent(core.Event{Type: core.EventDone, Usage: &providers.Usage{InputTokens: 1, OutputTokens: 2}})
	if !m.running || m.totalIn != 1 || m.totalOut != 2 {
		t.Fatal("run should remain active until completion and record usage")
	}
}

func TestAgentFinishedSyncsHistory(t *testing.T) {
	m := testModel(t)
	m.running = true
	hist := []providers.Message{{Role: providers.RoleUser, Content: "hi"}}
	updated, _ := m.Update(agentFinishedMsg{history: hist})
	m2 := updated.(Model)
	if m2.running {
		t.Error("should not be running after finish")
	}
	if len(m2.history) != 1 || m2.history[0].Content != "hi" {
		t.Errorf("history = %+v", m2.history)
	}
}

func TestInterruptKey(t *testing.T) {
	m := testModel(t)
	m.running = true
	canceled := false
	m.cancel = func() { canceled = true }
	m.input.SetValue("draft follow-up")
	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	m = updated.(Model)
	if !canceled || !m.stopping || !m.running {
		t.Fatal("Ctrl+C should request cancellation and wait for the agent")
	}
	updated, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = updated.(Model)
	if m.input.Value() != "draft follow-up" {
		t.Fatal("Enter while stopping should keep the draft")
	}
	updated, _ = m.Update(agentFinishedMsg{err: context.Canceled})
	m = updated.(Model)
	if m.running || m.stopping {
		t.Fatal("the composer should be ready after cancellation completes")
	}
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC}); cmd == nil {
		t.Fatal("Ctrl+C should quit when idle")
	}
}

func TestImportSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := testModel(t)
	// Build a fake session file.
	s := session.New("anthropic", "model-x")
	s.Messages = []providers.Message{{Role: providers.RoleUser, Content: "hello"}}
	s.TotalIn, s.TotalOut, s.Turns, s.ToolCalls = 10, 5, 2, 1
	s.ToolUse = map[string]int{"read": 1}
	dir := filepath.Join(home, ".takumi", "sessions")
	os.MkdirAll(dir, 0700)
	data, _ := json.Marshal(s)
	path := filepath.Join(dir, "imported.json")
	os.WriteFile(path, data, 0600)

	m.handleCommand("/import " + path)
	if len(m.history) != 1 || m.history[0].Content != "hello" {
		t.Error("/import should load the session history")
	}
	if m.toolUse["read"] != 1 {
		t.Error("/import should restore per-tool counts")
	}

	// Bad file.
	m.handleCommand("/import /nonexistent.json")
	// Corrupt file.
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte("not json"), 0600)
	m.handleCommand("/import " + bad)
	// No args.
	m.handleCommand("/import")
}

func TestInsights(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	m := testModel(t)
	// Two sessions with stats.
	for i, model := range []string{"m1", "m2"} {
		s := session.New("anthropic", model)
		s.Messages = []providers.Message{{Role: providers.RoleUser, Content: "hi"}}
		s.TotalIn, s.TotalOut = 100*(i+1), 50*(i+1)
		s.Turns, s.ToolCalls = i+1, i+2
		s.ToolUse = map[string]int{"read": i + 1, "bash": 1}
		if err := session.Save(s); err != nil {
			t.Fatal(err)
		}
	}
	m.handleCommand("/insights")
	joined := strings.Join(m.lines, "\n")
	for _, want := range []string{"sessions:", "tokens:", "300 in / 150 out", "top tools:", "read"} {
		if !strings.Contains(joined, want) {
			t.Errorf("/insights should contain %q", want)
		}
	}
}

func TestLoginLogout(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Seed a config with an env-var reference to prove it's preserved.
	cfgDir := filepath.Join(home, ".takumi")
	os.MkdirAll(cfgDir, 0700)
	os.WriteFile(filepath.Join(cfgDir, "config.yaml"),
		[]byte("default_provider: openrouter\nproviders:\n- name: openrouter\n  api_key: ${OPENROUTER_API_KEY}\n  model: x\n- name: anthropic\n  api_key: ${ANTHROPIC_API_KEY}\nmode: auto\nmax_turns: 25\n"), 0600)

	m := testModel(t)
	m.handleCommand("/login openrouter sk-test-123")
	data, _ := os.ReadFile(filepath.Join(cfgDir, "config.yaml"))
	text := string(data)
	if !strings.Contains(text, "sk-test-123") {
		t.Error("/login should write the key")
	}
	if !strings.Contains(text, "${ANTHROPIC_API_KEY}") {
		t.Error("/login must preserve ${ENV_VAR} references for other providers")
	}

	m.handleCommand("/logout openrouter")
	data, _ = os.ReadFile(filepath.Join(cfgDir, "config.yaml"))
	if strings.Contains(string(data), "sk-test-123") {
		t.Error("/logout should remove the key")
	}
	if !strings.Contains(string(data), "${ANTHROPIC_API_KEY}") {
		t.Error("/logout must preserve other providers")
	}

	// Usage errors.
	m.handleCommand("/login")
	m.handleCommand("/logout")
}

func TestSkillInvokeAndDoctor(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// Install two skills.
	for _, name := range []string{"review", "summarize"} {
		dir := filepath.Join(home, ".takumi", "skills", name)
		os.MkdirAll(dir, 0755)
		os.WriteFile(filepath.Join(dir, "SKILL.md"),
			[]byte("---\ndescription: does "+name+"\n---\nDo "+name+" now."), 0644)
	}
	m := testModel(t)
	// /skills lists them.
	m.handleCommand("/skills")
	joined := strings.Join(m.lines, "\n")
	if !strings.Contains(joined, "review") || !strings.Contains(joined, "summarize") {
		t.Error("/skills should list both skills")
	}
	// /skill-doctor flags both as never invoked.
	m.handleCommand("/skill-doctor")
	joined = strings.Join(m.lines, "\n")
	if !strings.Contains(joined, "never invoked") {
		t.Error("/skill-doctor should flag unused skills")
	}
	// Unknown skill.
	m.handleCommand("/skill nope")
	// NOTE: /skill <name> starts a real agent run; not exercised here
	// (needs a provider). Invocation tracking is covered by runSkillCommand
	// indirectly; doctor output above covers the zero-state.
}

func TestTreeCommand(t *testing.T) {
	m := testModel(t)
	t.Setenv("HOME", t.TempDir()) // isolate session dir

	// Save current session, branch twice, then render the tree.
	m.sess.Messages = []providers.Message{{Role: providers.RoleUser, Content: "root task"}}
	if err := session.Save(m.sess); err != nil {
		t.Fatal(err)
	}
	rootID := m.sess.ID
	b1 := session.Branch(m.sess)
	if err := session.Save(b1); err != nil {
		t.Fatal(err)
	}

	// Adopt the branch as current, then /tree should show root + branch.
	m.adoptSession(b1)
	m.lines = nil
	if quit, _ := m.handleCommand("/tree"); quit {
		t.Error("/tree should not quit")
	}
	out := strings.Join(m.lines, "\n")
	if !strings.Contains(out, rootID) {
		t.Errorf("tree missing root id:\n%s", out)
	}
	if !strings.Contains(out, b1.ID) {
		t.Errorf("tree missing branch id:\n%s", out)
	}
	if !strings.Contains(out, "← current") {
		t.Errorf("tree missing current marker:\n%s", out)
	}
	if !strings.Contains(out, "●") {
		t.Errorf("tree missing current bullet:\n%s", out)
	}
}

func TestDifferentialRenderSkipsNoop(t *testing.T) {
	m := testModel(t)
	m.lines = []string{"hello"}
	// A no-op event (focus mode hides tool lines) must not change lines.
	m.focusMode = true
	before := len(m.lines)
	m.handleAgentEvent(core.Event{Type: core.EventToolStart, ToolName: "read", ToolArgs: "{}"})
	if len(m.lines) != before {
		t.Error("focus mode should skip tool lines")
	}
	// lastLine helper sanity.
	if lastLine(nil) != "" || lastLine([]string{"a", "b"}) != "b" {
		t.Error("lastLine broken")
	}
	// A real delta must be detected as a change.
	lb, last := len(m.lines), lastLine(m.lines)
	m.handleAgentEvent(core.Event{Type: core.EventTextDelta, Text: " world"})
	if len(m.lines) == lb && lastLine(m.lines) == last {
		t.Error("text delta should register as a change")
	}
}

func TestCompactionSettings(t *testing.T) {
	m := testModel(t)
	if m.keepRecentTokens <= 0 || m.reserveTokens <= 0 {
		t.Error("compaction defaults not set")
	}
	if quit, _ := m.handleCommand("/compaction"); quit {
		t.Error("/compaction should not quit")
	}
	out := strings.Join(m.lines, "\n")
	if !strings.Contains(out, "keep recent") {
		t.Errorf("missing keep recent display:\n%s", out)
	}
	m.lines = nil
	if quit, _ := m.handleCommand("/compaction keep 5000"); quit {
		t.Error("should not quit")
	}
	if m.keepRecentTokens != 5000 {
		t.Errorf("keepRecentTokens = %d, want 5000", m.keepRecentTokens)
	}
	m.lines = nil
	if quit, _ := m.handleCommand("/compaction bogus 5"); quit {
		t.Error("should not quit")
	}
	if !strings.Contains(strings.Join(m.lines, "\n"), "usage:") {
		t.Error("expected usage message for bad subcommand")
	}
}

// TestRunErrorRenderedOnce is a regression test for the double-printed
// "error:" line seen in the TUI: agent.Run emits core.EventError AND returns
// the same error, so without dedupe both paths render it.
func TestRunErrorRenderedOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	m := testModel(t)
	m.running = true
	m.runErrShown = false
	boom := errors.New("provider exploded")
	m.handleAgentEvent(core.Event{Type: core.EventError, Err: boom})
	um, _ := m.Update(agentFinishedMsg{err: errors.New("provider exploded")})
	m = um.(Model)
	n := 0
	for _, l := range m.lines {
		if strings.Contains(l, "provider exploded") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("run error rendered %d times, want exactly 1 (lines=%q)", n, m.lines)
	}
	// A new run must render a repeated error again.
	m.running = true
	m.runErrShown = false
	m.handleAgentEvent(core.Event{Type: core.EventError, Err: boom})
	n = 0
	for _, l := range m.lines {
		if strings.Contains(l, "provider exploded") {
			n++
		}
	}
	if n != 2 {
		t.Errorf("after a new run, error count = %d, want 2 (one per run)", n)
	}
}

func TestApprovalFitsSmallTerminalAndPreservesDraft(t *testing.T) {
	m := testModel(t)
	m.running = true
	m.input.SetValue("next task")
	model, _ := m.Update(tea.WindowSizeMsg{Width: 25, Height: 8})
	m = model.(Model)

	req := &approvalReq{
		ctx:      context.Background(),
		toolName: "write",
		args:     `{"path":"notes.txt","content":"` + strings.Repeat("界", 80) + `"}`,
		resp:     make(chan approvalResp, 1),
	}
	model, _ = m.Update(approvalMsg{req: req})
	m = model.(Model)
	view := m.View()
	if got := len(strings.Split(view, "\n")); got != m.height {
		t.Fatalf("approval view has %d rows, want %d\n%s", got, m.height, view)
	}
	for _, row := range strings.Split(view, "\n") {
		if width := lipgloss.Width(row); width > m.width {
			t.Errorf("row has width %d, want at most %d", width, m.width)
		}
	}
	if !strings.Contains(view, "Y Allow") || !strings.Contains(view, "PgUp Review") {
		t.Fatalf("approval controls were clipped:\n%s", view)
	}

	model, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y"), Paste: true})
	m = model.(Model)
	if m.pendingAppr == nil || len(req.resp) != 0 {
		t.Fatal("paste should not approve the tool")
	}
	model, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = model.(Model)
	if m.pendingAppr != nil || m.input.Value() != "next task" {
		t.Fatal("denying should close approval and restore the draft")
	}
	select {
	case result := <-req.resp:
		if result.allow {
			t.Fatal("Escape should deny the tool")
		}
	default:
		t.Fatal("approval did not receive a verdict")
	}
}
