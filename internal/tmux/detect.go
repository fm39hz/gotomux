package tmux

import (
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fm39hz/gotomux/internal/toolclass"
	"github.com/shirou/gopsutil/v4/process"
)

// procIndex: process snapshot for a whole Freeze (gopsutil - portable).
type procIndex struct {
	children map[int32][]int32
	comm     map[int32]string
	exe      map[int32]string // absolute executable, "" when unreadable
}

var (
	procIdxCache    *procIndex
	procIdxCachedAt time.Time
	procIdxMu       sync.Mutex
	procIdxTTL      = 2 * time.Second
)

// SetProcCacheTTL applies config's proc_cache_ttl. Process entry points call it
// once; a non-positive value keeps the default.
func SetProcCacheTTL(d time.Duration) {
	if d <= 0 {
		return
	}
	procIdxMu.Lock()
	procIdxTTL = d
	procIdxMu.Unlock()
}

// loadProcIndex: one process table snapshot via gopsutil (no ps/fork).
// Cached for proc_cache_ttl (default 2s) — pane commands rarely change mid-freeze.
func loadProcIndex() *procIndex { return procIndexSnapshot(false) }

// procIndexSnapshot returns the cached snapshot, or a fresh one when it has
// expired or fresh is set.
func procIndexSnapshot(fresh bool) *procIndex {
	procIdxMu.Lock()
	defer procIdxMu.Unlock()

	if !fresh && procIdxCache != nil && time.Since(procIdxCachedAt) < procIdxTTL {
		return procIdxCache
	}
	idx := &procIndex{
		children: map[int32][]int32{},
		comm:     map[int32]string{},
		exe:      map[int32]string{},
	}
	procs, err := process.Processes()
	if err != nil {
		procIdxCache = idx
		procIdxCachedAt = time.Now()
		return idx
	}
	for _, p := range procs {
		pid := p.Pid
		ppid, err := p.Ppid()
		if err != nil {
			continue
		}
		name, err := p.Name()
		if err != nil || name == "" {
			if exe, e2 := p.Exe(); e2 == nil && exe != "" {
				name = filepath.Base(exe)
			}
		}
		name = strings.ToLower(filepath.Base(name))
		idx.comm[pid] = name
		if exe, e2 := p.Exe(); e2 == nil && exe != "" {
			idx.exe[pid] = exe
		}
		idx.children[ppid] = append(idx.children[ppid], pid)
	}
	procIdxCache = idx
	procIdxCachedAt = time.Now()
	return idx
}

// procCmdline reads one process's argv; a variable so tests can stub /proc.
var procCmdline = func(pid int32) []string {
	p, err := process.NewProcess(pid)
	if err != nil {
		return nil
	}
	argv, err := p.CmdlineSlice()
	if err != nil {
		return nil
	}
	return argv
}

// detectPaneCmd: non-shell current -> non-shell start -> tool in process tree.
// Returns binary base name only (e.g. "nvim"). An interpreter is never the
// answer when its script can be named: tmux reports `node` for the pi agent,
// which is a different tool from every other node program.
func detectPaneCmd(currentCmd, startCmd string, pid int32, procs *procIndex) string {
	if base := toolclass.Intent(currentCmd); base != "" {
		if !toolclass.IsInterpreter(base) {
			return base
		}
		if tool := scriptBehind(startCmd, pid, procs); tool != "" {
			return tool
		}
		return base
	}
	if base := toolclass.Intent(startCmd); base != "" {
		return base
	}
	// raw base even if not in preferred list (non-shell)
	if base := toolclass.Base(currentCmd); base != "" && !toolclass.IsShell(base) {
		return base
	}
	if base := toolclass.Base(startCmd); base != "" && !toolclass.IsShell(base) {
		return base
	}
	if pid <= 0 || procs == nil {
		return ""
	}
	tool, tpid := procs.findTool(pid, 4)
	if toolclass.IsInterpreter(tool) {
		if script := toolclass.ScriptTool(procCmdline(tpid)); script != "" && !toolclass.IsInterpreter(script) {
			return script
		}
	}
	return tool
}

// scriptBehind names the script an interpreter pane runs: from the pane's start
// command when it launched it (`pi`, `node cli.js`), else from the argv of the
// interpreter process in the pane's tree (a shell where `pi` was typed).
func scriptBehind(startCmd string, pid int32, procs *procIndex) string {
	if tool := toolclass.ScriptTool(strings.Fields(startCmd)); tool != "" && !toolclass.IsShell(tool) && !toolclass.IsInterpreter(tool) {
		return tool
	}
	if pid <= 0 || procs == nil {
		return ""
	}
	if toolclass.IsInterpreter(procs.comm[pid]) {
		if tool := toolclass.ScriptTool(procCmdline(pid)); tool != "" && !toolclass.IsInterpreter(tool) {
			return tool
		}
	}
	tool, tpid := procs.findTool(pid, 4)
	if !toolclass.IsInterpreter(tool) {
		return ""
	}
	if script := toolclass.ScriptTool(procCmdline(tpid)); !toolclass.IsInterpreter(script) {
		return script
	}
	return ""
}

// resolvePaneCmdPath: absolute executable behind the detected tool name, for
// replay in environments where the bare name may not resolve. Searches the
// pane leader first, then the process tree — the same order findTool uses.
// Returns "" when nothing matches or no snapshot is available.
func resolvePaneCmdPath(name string, panePid int32, procs *procIndex) string {
	if name == "" || panePid <= 0 || procs == nil {
		return ""
	}
	want := strings.ToLower(name)
	type node struct {
		pid   int32
		depth int
	}
	q := []node{{panePid, 0}}
	seen := map[int32]bool{panePid: true}
	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		if procs.comm[n.pid] == want {
			if exe := procs.exe[n.pid]; exe != "" {
				return exe
			}
		}
		if n.depth >= 4 {
			continue
		}
		for _, child := range procs.children[n.pid] {
			if seen[child] {
				continue
			}
			seen[child] = true
			q = append(q, node{child, n.depth + 1})
		}
	}
	return ""
}

func binBase(cmd string) string {
	return toolclass.Base(cmd)
}

// findTool: BFS children; prefer toolclass preferred set, else first non-shell.
// Returns the tool name and the pid it was found at.
func (p *procIndex) findTool(rootPID int32, maxDepth int) (string, int32) {
	type node struct {
		pid   int32
		depth int
	}
	q := []node{{rootPID, 0}}
	seen := map[int32]bool{rootPID: true}
	var fallback string
	var fallbackPID int32

	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		if n.depth > 0 {
			name := p.comm[n.pid]
			if name != "" {
				if toolclass.IsPreferred(name) {
					return name, n.pid
				}
				if fallback == "" && !toolclass.IsShell(name) {
					fallback, fallbackPID = name, n.pid
				}
			}
		}
		if n.depth >= maxDepth {
			continue
		}
		for _, child := range p.children[n.pid] {
			if seen[child] {
				continue
			}
			seen[child] = true
			q = append(q, node{child, n.depth + 1})
		}
	}
	return fallback, fallbackPID
}

// PaneTool names the tool a live pane runs in its foreground, or "" for a
// shell. It reads the process table only for an interpreter pane whose start
// command does not name the script, so a poll stays cheap.
func PaneTool(currentCmd, startCmd string, pid int32) string {
	cur := toolclass.Intent(currentCmd)
	if cur == "" {
		return ""
	}
	if !toolclass.IsInterpreter(cur) {
		return cur
	}
	if tool := scriptBehind(startCmd, 0, nil); tool != "" {
		return tool
	}
	tool := detectPaneCmd(currentCmd, startCmd, pid, loadProcIndex())
	if toolclass.IsInterpreter(tool) {
		// The cached snapshot may predate the process: a script typed a
		// moment ago is not in it yet. One fresh read settles it.
		tool = detectPaneCmd(currentCmd, startCmd, pid, procIndexSnapshot(true))
	}
	return tool
}
