package template

import (
	"log"
	"os/exec"
	"time"

	"github.com/fm39hz/gotomux/internal/model"
	"github.com/fm39hz/gotomux/internal/project"
	"github.com/fm39hz/gotomux/internal/store"
	"github.com/fm39hz/gotomux/internal/toolclass"
)

// Tool binding: a shape is keyed by tool class, so its "agent" slot means
// "this project's agent". The concrete tool is chosen per project (claude in
// one, codex in another, omp in a third) from tool_binding, learned on freeze
// and from the daemon's observation of live panes.
//
// Determinism: the choice is made exactly once, when a session is baked. The
// baked recipe carries the concrete command from then on, so loading,
// reloading or reconciling that session never consults bindings again, and
// later learning can only affect sessions baked afterwards.

// bindableClass reports the classes whose members are interchangeable for a
// project. Anything else (a named tool like btop) is used as written.
func bindableClass(class string) bool {
	switch class {
	case "editor", "files", "git", "agent":
		return true
	}
	return false
}

// PaneToolClass returns the bindable class and tool for a pane command, or
// ok=false when the pane is a shell or a tool without an interchangeable class.
func PaneToolClass(cmd string) (class, tool string, ok bool) {
	tool = toolclass.Intent(cmd)
	if tool == "" {
		return "", "", false
	}
	class = toolclass.ClassLabel(tool)
	return class, tool, bindableClass(class)
}

// ObserveTools records which tools a frozen session uses in its project. One
// hit per (class, tool) per freeze, however many panes run it.
func ObserveTools(st store.Storer, p *model.Session) {
	repo, ok := st.(store.ToolBindingRepository)
	if !ok || p == nil || p.Cwd == "" {
		return
	}
	root := project.FindProjectRoot(p.Cwd)
	now := time.Now().Unix()
	seen := map[[2]string]bool{}
	for _, w := range p.Windows {
		for _, pn := range w.Panes {
			class, tool, ok := PaneToolClass(pn.Cmd)
			if !ok || seen[[2]string{class, tool}] {
				continue
			}
			seen[[2]string{class, tool}] = true
			if err := repo.RecordToolUse(root, class, tool, now); err != nil {
				log.Printf("record tool use: %v", err)
			}
		}
	}
}

// lookPath is exec.LookPath; a variable so tests do not depend on what the
// machine has installed.
var lookPath = exec.LookPath

// toolResolver picks the concrete tool for each class slot of one bake. Each
// class is resolved once, so every slot of a class in the session agrees.
type toolResolver struct {
	repo  store.ToolBindingRepository
	root  string
	keep  map[string]bool // classes the template deliberately mixes
	cache map[string]string
}

func newToolResolver(st store.Storer, tmpl *model.Session, root string) *toolResolver {
	r := &toolResolver{root: root, keep: map[string]bool{}, cache: map[string]string{}}
	if repo, ok := st.(store.ToolBindingRepository); ok {
		r.repo = repo
	}
	// A template that runs two different tools of one class side by side
	// (claude next to codex) is a deliberate comparison, not a slot: keep it.
	first := map[string]string{}
	for _, w := range tmpl.Windows {
		for _, pn := range w.Panes {
			class, tool, ok := PaneToolClass(pn.Cmd)
			if !ok {
				continue
			}
			if prev, seen := first[class]; seen && prev != tool {
				r.keep[class] = true
			}
			first[class] = tool
		}
	}
	return r
}

func (r *toolResolver) resolve(cmd string) string {
	if r == nil || r.repo == nil {
		return cmd
	}
	class, _, ok := PaneToolClass(cmd)
	if !ok || r.keep[class] {
		return cmd
	}
	if tool, done := r.cache[class]; done {
		return tool
	}
	tool := cmd
	// A learned name is only used when it launches here: a tool named after
	// its package (pi-coding-agent) is a fine class signal but no command.
	if got, ok := r.repo.PreferredTool(r.root, class); ok && got != cmd {
		if _, err := lookPath(got); err == nil {
			tool = got
		}
	}
	r.cache[class] = tool
	return tool
}
