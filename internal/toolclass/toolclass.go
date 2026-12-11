// Package toolclass is the single vocabulary for pane tools, chrome roles, and TUI icons.
// Hardcoded on purpose: this is product policy, not an external protocol.
package toolclass

import (
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Kind is a portable role class for a tool binary.
type Kind int

const (
	KindUnknown Kind = iota
	KindShell
	KindEditor
	KindFiles
	KindGit
	KindAgent
	KindOther
)

// shells: not restored as pane cmd / not tool intent
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "fish": true,
	"nu": true, "nushell": true, "dash": true, "ash": true,
	"elvish": true, "xonsh": true, "pwsh": true, "powershell": true,
	"tmux": true, "login": true,
	"gotomux": true, // self — never persist the picker as pane cmd
}

// preferred: binaries we keep when walking process trees
var preferred = map[string]bool{
	"nvim": true, "vim": true, "vi": true, "hx": true, "helix": true,
	"emacs": true, "nano": true, "micro": true,
	"lazygit": true, "gitui": true, "tig": true,
	"yazi": true, "lf": true, "ranger": true, "nnn": true, "broot": true,
	"btop": true, "htop": true, "top": true, "bottom": true, "nvtop": true,
	"claude": true, "opencode": true, "codex": true, "aider": true, "pi": true,
	"omp": true, "gemini": true, "copilot": true,
	"python": true, "python3": true, "node": true, "bun": true, "deno": true,
	"go": true, "cargo": true, "godot": true, "dotnet": true,
	"ssh": true, "mosh": true,
}

// overrides is the user's [tools] table from config.toml: binary -> Kind. It is
// set once per process at the entry point (and on daemon config reload) and
// read lock-free on every Classify.
var overrides atomic.Pointer[map[string]Kind]

// Configure installs the [tools] classification from config.toml, mapping a
// class name (editor, files, git, agent) to the binaries that belong to it.
// It replaces any earlier table. Shells cannot be reclassified: being a shell
// decides whether a pane command is persisted at all.
func Configure(byClass map[string][]string) {
	// Fixed class order, first listing wins: ranging over the map would let a
	// binary listed under two classes land in either, differently per run.
	m := map[string]Kind{}
	for _, class := range []string{"editor", "files", "git", "agent"} {
		kind := kindForClass(class)
		for _, b := range byClass[class] {
			if b = Base(b); b != "" && !shells[b] {
				if _, taken := m[b]; !taken {
					m[b] = kind
				}
			}
		}
	}
	overrides.Store(&m)
}

func kindForClass(class string) Kind {
	switch strings.ToLower(strings.TrimSpace(class)) {
	case "editor":
		return KindEditor
	case "files":
		return KindFiles
	case "git":
		return KindGit
	case "agent":
		return KindAgent
	default:
		return KindUnknown
	}
}

// agentMarkers name-match tools that are not in the vocabulary yet. A script
// tool resolves to its package name (pi-coding-agent), so the package that
// ships an agent usually says so.
var agentMarkers = []string{"coding-agent", "claude", "codex", "copilot", "gemini", "aider"}

// Classify maps a binary base name to Kind: config [tools] first, then the
// built-in vocabulary, then the agent name heuristic.
func Classify(bin string) Kind {
	bin = Base(bin)
	if bin == "" {
		return KindUnknown
	}
	if shells[bin] {
		return KindShell
	}
	if m := overrides.Load(); m != nil {
		if k, ok := (*m)[bin]; ok {
			return k
		}
	}
	switch bin {
	case "nvim", "vim", "vi", "hx", "helix", "emacs", "nano", "micro", "editor":
		return KindEditor
	case "yazi", "lf", "ranger", "nnn", "broot", "files", "file":
		return KindFiles
	case "lazygit", "gitui", "tig", "git":
		return KindGit
	case "opencode", "claude", "codex", "aider", "pi", "omp", "gemini", "copilot", "agent":
		return KindAgent
	}
	for _, m := range agentMarkers {
		if strings.Contains(bin, m) {
			return KindAgent
		}
	}
	return KindOther
}

// ClassLabel returns the fork-class name for a tool binary.
// Classes are the portable grouping key for fork matching.
// KindEditor→"editor", KindShell→"shell", KindFiles→"files",
// KindGit→"git", KindAgent→"agent", others→the binary name itself.
func ClassLabel(bin string) string {
	bin = Base(bin)
	if bin == "" || IsShell(bin) {
		return "shell"
	}
	switch Classify(bin) {
	case KindEditor:
		return "editor"
	case KindFiles:
		return "files"
	case KindGit:
		return "git"
	case KindAgent:
		return "agent"
	default:
		return bin
	}
}

// IsShell reports shell/login wrappers.
func IsShell(bin string) bool {
	return shells[Base(bin)]
}

// IsPreferred is used when walking process trees (prefer known tools).
func IsPreferred(bin string) bool {
	return preferred[Base(bin)]
}

// Intent: empty if shell/unknown empty; else basename tool.
func Intent(cmd string) string {
	base := Base(cmd)
	if base == "" || IsShell(base) {
		return ""
	}
	return base
}

// ChromeRole: tab title role from tool (portable).
// Agents keep their binary name for multi-agent glance.
func ChromeRole(tool string) string {
	tool = Base(tool)
	if tool == "" {
		return "shell"
	}
	switch Classify(tool) {
	case KindEditor:
		return "editor"
	case KindFiles:
		return "files"
	case KindGit:
		return "git"
	case KindAgent:
		return tool
	case KindShell:
		return "shell"
	default:
		if len(tool) <= 16 {
			return tool
		}
		return "shell"
	}
}

// Base: first field basename, lower, strip leading '-'.
func Base(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	cmd = strings.TrimPrefix(cmd, "-")
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(filepath.Base(fields[0]))
}

// interpreters run a script whose name is the tool's real identity: tmux and
// /proc both report `node` for the pi agent.
var interpreters = map[string]bool{
	"node": true, "nodejs": true, "bun": true, "deno": true,
	"python": true, "python3": true, "ruby": true, "perl": true,
	"tsx": true, "ts-node": true,
}

// IsInterpreter reports a runtime whose script, not the runtime, is the tool.
func IsInterpreter(bin string) bool {
	b := Base(bin)
	if interpreters[b] {
		return true
	}
	// python3.12 and friends
	return strings.HasPrefix(b, "python3.")
}

// genericScript names say nothing about the tool; the package directory does.
var genericScript = map[string]bool{
	"cli": true, "index": true, "main": true, "bin": true, "app": true,
	"run": true, "start": true, "__main__": true, "entry": true,
}

// packageDirs are layout directories between a package root and its entry.
var packageDirs = map[string]bool{
	"dist": true, "bin": true, "lib": true, "src": true, "build": true,
	"out": true, "cli": true, "esm": true, "cjs": true,
}

// ScriptTool names the tool an argv runs. For an interpreter it is the script:
// `node /x/bin/pi` -> pi, `node /x/pi-coding-agent/dist/cli.js` ->
// pi-coding-agent, `python -m aider` -> aider. Otherwise it is argv[0]'s base.
// Pure: argv comes from the caller (tmux start command or /proc cmdline).
func ScriptTool(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	if !IsInterpreter(argv[0]) {
		return Base(argv[0])
	}
	runtime := Base(argv[0])
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "-m" && strings.HasPrefix(runtime, "python") && i+1 < len(argv):
			return strings.ToLower(strings.SplitN(argv[i+1], ".", 2)[0])
		case a == "run" && runtime == "deno" || a == "run" && runtime == "bun" || a == "x" && runtime == "bun":
			continue
		case strings.HasPrefix(a, "-"):
			continue
		}
		return scriptName(a)
	}
	return runtime
}

func scriptName(path string) string {
	path = filepath.Clean(path)
	name := strings.ToLower(filepath.Base(path))
	for _, ext := range []string{".js", ".mjs", ".cjs", ".ts", ".mts", ".py", ".rb", ".pl"} {
		name = strings.TrimSuffix(name, ext)
	}
	if !genericScript[name] {
		return name
	}
	dir := filepath.Dir(path)
	for dir != "." && dir != string(filepath.Separator) {
		b := strings.ToLower(filepath.Base(dir))
		if !packageDirs[b] {
			return b
		}
		dir = filepath.Dir(dir)
	}
	return name
}
