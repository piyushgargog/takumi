// Command takumi is the CLI for the Takumi AI coding harness.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"takumi/internal/config"
	"takumi/internal/core"
	"takumi/internal/hooks"
	"takumi/internal/mcp"
	"takumi/internal/policy"
	"takumi/internal/providers"
	"takumi/internal/skills"
	"takumi/internal/tools"
	"takumi/internal/tui"
)

// errUsageShown marks errors whose message the flag package already printed
// (parse errors print themselves with ContinueOnError), so main must not
// print them a second time.
var errUsageShown = errors.New("usage already shown")

func main() {
	if err := run(); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		if !errors.Is(err, errUsageShown) {
			fmt.Fprintf(os.Stderr, "takumi: %v\n", err)
		}
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return cmdTUI(os.Args[1:])
	}
	// Flags before any subcommand go to the TUI (e.g. takumi --provider openrouter).
	if strings.HasPrefix(os.Args[1], "-") {
		return cmdTUI(os.Args[1:])
	}
	switch os.Args[1] {
	case "run":
		return cmdRun(os.Args[2:])
	case "help":
		usage()
		return nil
	case "version":
		fmt.Println("takumi " + tui.Version)
		return nil
	default:
		usage()
		return fmt.Errorf("unknown command %q", os.Args[1])
	}
}

func usage() {
	fmt.Println(`takumi — AI coding harness

Usage:
  takumi                         Interactive TUI (default)
  takumi run "task description"   Run the agent headless on a task
  takumi version                   Print version

Options:
  --provider NAME   anthropic | openai | openrouter | deepseek | ollama (default from config)
  --model MODEL     Model override
  --workdir DIR     Project directory (default: current directory)
  --max-turns N     Max agent turns (default from config)`)
}

// setupAgent loads config and builds the agent. Shared by TUI and run.
// It also starts configured MCP servers; the caller must Close the manager.
func setupAgent(ctx context.Context, providerName, model, workdir string, maxTurns int) (*core.Agent, *mcp.Manager, string, string, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, "", "", err
	}
	if providerName == "" {
		providerName = cfg.DefaultProvider
	}
	pc := cfg.Provider(providerName)
	if pc == nil {
		return nil, nil, "", "", fmt.Errorf("provider %q not configured (see ~/.takumi/config.yaml)", providerName)
	}
	if pc.APIKey == "" && providerName != "ollama" {
		return nil, nil, "", "", fmt.Errorf("no API key for provider %q (set the %s env var or edit ~/.takumi/config.yaml)",
			providerName, strings.ToUpper(providerName)+"_API_KEY")
	}
	wd := workdir
	if wd == "" {
		wd, err = os.Getwd()
		if err != nil {
			return nil, nil, "", "", err
		}
	}
	wd, err = filepath.Abs(wd)
	if err != nil {
		return nil, nil, "", "", err
	}
	info, err := os.Stat(wd)
	if err != nil {
		return nil, nil, "", "", fmt.Errorf("workdir: %w", err)
	}
	if !info.IsDir() {
		return nil, nil, "", "", fmt.Errorf("workdir %q is not a directory", wd)
	}
	turns := maxTurns
	if turns <= 0 {
		turns = cfg.MaxTurns
	}
	p := providers.New(pc.Name, pc.APIKey, pc.BaseURL, firstNonEmpty(model, pc.Model))
	if p == nil {
		return nil, nil, "", "", fmt.Errorf("unknown provider %q", pc.Name)
	}
	modelName := firstNonEmpty(model, pc.Model, "(default)")
	reg := tools.DefaultRegistry()
	// MCP servers: connect and register their tools. A failing server is
	// fatal at startup — a half-connected toolset is worse than none.
	mcpCfgs := map[string]mcp.ServerConfig{}
	for name, sc := range cfg.MCPServers {
		mcpCfgs[name] = mcp.ServerConfig{Command: sc.Command, Args: sc.Args, Env: sc.Env}
	}
	mgr, err := mcp.NewManager(ctx, reg, mcpCfgs)
	if err != nil {
		return nil, nil, "", "", err
	}
	agent := core.NewAgent(p, reg, &tools.Context{Workdir: wd, MutQueue: tools.NewMutationQueue()}, "", turns)
	// Headless run: no interactive approver -> Prompt verdicts fail closed.
	agent.SetPolicy(policy.New(cfg.Mode), nil)
	// Hooks from config.
	hookCfg := map[string][]hooks.Hook{}
	for name, hs := range cfg.Hooks {
		for _, h := range hs {
			hookCfg[name] = append(hookCfg[name], hooks.Hook{Command: h.Command, Timeout: h.Timeout})
		}
	}
	agent.SetHooks(hooks.New(hookCfg))
	// Skills from ~/.takumi/skills and <workdir>/.takumi/skills.
	home, _ := os.UserHomeDir()
	agent.SetSkills(skills.Load(filepath.Join(home, ".takumi", "skills"), filepath.Join(wd, ".takumi", "skills")))
	return agent, mgr, providerName, modelName, nil
}

func cmdTUI(args []string) error {
	fs := flag.NewFlagSet("takumi", flag.ContinueOnError)
	providerName := fs.String("provider", "", "provider name")
	model := fs.String("model", "", "model override")
	workdir := fs.String("workdir", "", "project directory")
	maxTurns := fs.Int("max-turns", 0, "max turns")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err // main exits 0 without printing
		}
		return errUsageShown
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q (use takumi run for headless tasks)", fs.Arg(0))
	}
	agent, mgr, pname, mname, err := setupAgent(context.Background(), *providerName, *model, *workdir, *maxTurns)
	if err != nil {
		return err
	}
	defer mgr.Close()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	return tui.Run(agent, policy.New(cfg.Mode), pname, mname,
		func(model string) providers.Provider {
			pc := cfg.Provider(pname)
			if pc == nil {
				return nil
			}
			return providers.New(pname, pc.APIKey, pc.BaseURL, model)
		})
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	providerName := fs.String("provider", "", "provider name")
	model := fs.String("model", "", "model override")
	workdir := fs.String("workdir", "", "project directory")
	maxTurns := fs.Int("max-turns", 0, "max turns")
	maxTokens := fs.Int("max-tokens", 0, "max tokens per request")
	if err := fs.Parse(orderRunArgs(fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err // main exits 0 without printing
		}
		return errUsageShown
	}
	task := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if task == "" {
		return fmt.Errorf("no task given")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	agent, mgr, pcName, modelName, err := setupAgent(ctx, *providerName, *model, *workdir, *maxTurns)
	if err != nil {
		return err
	}
	defer mgr.Close()
	if *maxTokens > 0 {
		agent.SetMaxTokens(*maxTokens)
	}

	fmt.Printf("takumi · %s · %s\n\n", pcName, modelName)
	_, err = agent.Run(ctx, []providers.Message{{Role: providers.RoleUser, Content: task}}, printEvent)
	fmt.Println()
	return err
}

// orderRunArgs allows options on either side of the task. The explicit
// separator still makes every subsequent argument literal task text.
func orderRunArgs(fs *flag.FlagSet, args []string) []string {
	options := make([]string, 0, len(args))
	var task []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			task = append(task, args[i+1:]...)
			break
		}
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			task = append(task, arg)
			continue
		}
		options = append(options, arg)
		name, _, inlineValue := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
		if !inlineValue && fs.Lookup(name) != nil && i+1 < len(args) {
			i++
			options = append(options, args[i])
		}
	}
	if len(task) == 0 {
		return options
	}
	return append(append(options, "--"), task...)
}

func printEvent(e core.Event) {
	switch e.Type {
	case core.EventTextDelta:
		fmt.Print(e.Text)
	case core.EventToolStart:
		fmt.Printf("\n\033[36m▶ %s\033[0m %s\n", e.ToolName, shorten(e.ToolArgs, 120))
	case core.EventToolResult:
		if e.ToolErr != nil {
			fmt.Printf("\033[31m  ✗ %v\033[0m\n", e.ToolErr)
		}
	case core.EventTurnEnd:
		fmt.Printf("\n\033[2m— turn %d —\033[0m\n", e.Turn)
	case core.EventDeclined:
		fmt.Printf("\n\033[33m⊘ %s declined: %s\033[0m\n", e.ToolName, e.Decline.Reason)
	case core.EventDone:
		if e.Usage != nil {
			fmt.Printf("\n\033[2m[tokens: %d in / %d out]\033[0m\n", e.Usage.InputTokens, e.Usage.OutputTokens)
		}
	case core.EventError:
		// Not rendered here: agent.Run also returns this error, and main()
		// prints it once as "takumi: <err>". Rendering here would double it.
	}
}

func shorten(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}
