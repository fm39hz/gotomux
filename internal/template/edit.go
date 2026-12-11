package template

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/fm39hz/gotomux/internal/model"
	"github.com/fm39hz/gotomux/internal/project"
	"github.com/fm39hz/gotomux/internal/store"
	"github.com/fm39hz/gotomux/internal/tmux"
)

// JSON format for shapes/presets - human product vocabulary only.
//
// Shape (essence - freeze/sticky mirror under shapes/<id>.json):
//
//	{
//	  "id": "shape-...",
//	  "label": "editor+v2+yazi",
//	  "fork": "abc12345678def01",
//	  "windows": [
//	    {"name": "editor", "panes": [{"cmd": "nvim"}]},
//	    {"name": "shell", "split": "even-vertical", "panes": [{}, {}]},
//	    {"name": "yazi", "panes": [{"cmd": "yazi"}]}
//	  ]
//	}
//
//	fork:  multi-window pattern key (hash of window class profile)
//	split: even-horizontal | even-vertical | main-* | tiled
//	       omit -> bake infers even-horizontal when panes > 1
//	cmd:   tool intent on that pane (nvim, yazi, opencode, ...); omit = shell
//	never: tmux dump strings, abs paths, % ratios, cwd on pure shapes
//
// Instance presets may add "cwd" for restore-that-session only, and "start"
// on a pane: the full command line it was started with (args included).
// Legacy keys "fork", "class", "layout" accepted on parse.

type presetJSON struct {
	// Shape product: id (stable) + label (human). Instance: name = session.
	ID      string       `json:"id,omitempty"`
	Label   string       `json:"label,omitempty"`
	Fork    string       `json:"fork,omitempty"`
	Name    string       `json:"name,omitempty"`
	Cwd     string       `json:"cwd,omitempty"`
	Windows []windowJSON `json:"windows"`
}

type windowJSON struct {
	Fork  string `json:"fork,omitempty"`
	Name  string `json:"name,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
	Split string `json:"split,omitempty"`
	// legacyLayout accepts old hand-edits / mirrors that still say "layout".
	LegacyLayout string     `json:"layout,omitempty"`
	Panes        []paneJSON `json:"panes"`
}

type paneJSON struct {
	Class string `json:"class,omitempty"`
	Cwd   string `json:"cwd,omitempty"`
	Cmd   string `json:"cmd,omitempty"`
	// CmdPath keeps the frozen absolute executable so replay does not depend
	// on the spawning environment's PATH.
	CmdPath string `json:"cmd_path,omitempty"`
	// Start is the full launch line (with arguments) of an instance preset.
	// Without it an edit round trip replaced `nvim -S s.vim` with `nvim`.
	Start string `json:"start,omitempty"`
}

func (w windowJSON) splitValue() string {
	if w.Split != "" {
		return w.Split
	}
	return w.LegacyLayout
}

// Format writes compact JSON for edit/hand-edit.
// Omits cwd when it equals session root (or empty for pure shapes).
// Window split uses product key "split" (not tmux's "layout").
func Format(p *model.Session) string {
	root := p.Cwd
	j := presetJSON{}
	// A shape has no paths. The name alone does not decide it: a preset called
	// "default" or "shape-x" used to lose its cwd on every edit.
	pureShape := p.Cwd == "" && (isShapeID(p.Name) || looksLikeShapeTree(p))
	if pureShape {
		// pure shape: id inside, label + fork for humans
		j.ID = p.Name
		if j.ID == "" || j.ID == "tmp" {
			j.ID = "shape"
		}
		j.Label = ShapeLabel(p)
		if fk := ShapeForkKey(p); fk != "" {
			j.Fork = fk
		}
	} else {
		j.Name = p.Name
		if root != "" {
			j.Cwd = root
		}
	}
	for _, w := range p.Windows {
		wj := windowJSON{
			Name:  w.Name,
			Split: tmux.LayoutForShape(w.Layout, len(w.Panes)),
		}
		if w.Cwd != "" && w.Cwd != root {
			wj.Cwd = w.Cwd
		}
		panes := w.Panes
		if len(panes) == 0 {
			panes = []model.Pane{{}}
		}
		for _, pn := range panes {
			pj := paneJSON{Cmd: pn.Cmd, CmdPath: pn.CmdPath}
			if !pureShape && pn.StartCmd != "" && pn.StartCmd != pn.Cmd {
				pj.Start = pn.StartCmd
			}
			cwd := pn.Cwd
			if cwd == "" {
				cwd = w.Cwd
			}
			if cwd != "" && cwd != root {
				pj.Cwd = cwd
			}
			wj.Panes = append(wj.Panes, pj)
		}
		j.Windows = append(j.Windows, wj)
	}
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return fmt.Sprintf(`{"name":%q}`, p.Name)
	}
	return string(b) + "\n"
}

func Parse(text string) (*model.Session, error) {
	var j presetJSON
	if err := json.Unmarshal([]byte(text), &j); err != nil {
		return nil, fmt.Errorf("json: %w", err)
	}
	name := j.Name
	if j.ID != "" {
		// shape file: runtime identity is id; label is display
		name = j.ID
	}
	if name == "" && j.Label != "" {
		name = j.Label
	}
	if name == "" {
		return nil, fmt.Errorf("missing id/name")
	}
	// shape ids and labels are both safe; session names stricter
	if j.ID == "" && !project.ValidSessionName(name) {
		return nil, fmt.Errorf("invalid name %q (no colon/control)", name)
	}
	if len(j.Windows) == 0 {
		return nil, fmt.Errorf("need at least one window")
	}
	p := &model.Session{Name: name, Cwd: j.Cwd}
	for i, w := range j.Windows {
		nPanes := len(w.Panes)
		if nPanes == 0 {
			nPanes = 1
		}
		split := w.splitValue()
		if split != "" && !tmux.IsNamedLayout(split) {
			// tmux dump -> portable class; never keep pixel soup in product format
			if tmux.IsLayoutDump(split) {
				split = tmux.LayoutForShape(split, nPanes)
			} else {
				return nil, fmt.Errorf("window %d: split %q (even-horizontal|even-vertical|main-*|tiled or omit)", i, split)
			}
		}
		pw := model.Window{
			Idx:    i,
			Name:   w.Name,
			Cwd:    w.Cwd,
			Layout: split,
		}
		if len(w.Panes) == 0 {
			cwd := w.Cwd
			if cwd == "" {
				cwd = p.Cwd
			}
			pw.Panes = []model.Pane{{Cwd: cwd}}
		} else {
			for k, pn := range w.Panes {
				cwd := pn.Cwd
				if cwd == "" {
					cwd = w.Cwd
				}
				if cwd == "" {
					cwd = p.Cwd
				}
				pw.Panes = append(pw.Panes, model.Pane{Idx: k, Cwd: cwd, Cmd: pn.Cmd, CmdPath: pn.CmdPath, StartCmd: pn.Start})
			}
		}
		if pw.Cwd == "" && len(pw.Panes) > 0 {
			pw.Cwd = pw.Panes[0].Cwd
		}
		p.Windows = append(p.Windows, pw)
	}
	return p, nil
}

func isShapeID(s string) bool {
	return s == "default" || strings.HasPrefix(s, "shape-")
}

func looksLikeShapeTree(p *model.Session) bool {
	if p == nil || p.Cwd != "" {
		return false
	}
	for _, w := range p.Windows {
		if w.Cwd != "" {
			return false
		}
		for _, pn := range w.Panes {
			if pn.Cwd != "" {
				return false
			}
		}
	}
	return len(p.Windows) > 0
}

// CommitEdit saves preset and, on rename, deletes old name + rebinds ranking telemetry.
func CommitEdit(st store.Storer, oldName string, np *model.Session) error {
	if st == nil || np == nil {
		return fmt.Errorf("commit edit: nil store or preset")
	}
	if oldName != "" {
		previous, err := st.Get(oldName)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read recipe before edit: %w", err)
		}
		if previous != nil {
			revised, err := reviseRecipe(model.RecipeFromSession(*previous), model.RecipeFromSession(*np))
			if err != nil {
				return fmt.Errorf("edit recipe identity: %w", err)
			}
			value := revised.Session()
			np = &value
		}
	}
	revisionStored := false
	if repo, ok := st.(store.RecipeRevisionRepository); ok {
		recipe := model.RecipeFromSession(*np)
		if err := repo.SaveRecipeRevision(recipe, oldName); err != nil {
			return err
		}
		revisionStored = true
	} else if err := st.Save(np); err != nil {
		return err
	}
	if oldName != "" && np.Name != oldName {
		if !revisionStored {
			_ = st.Delete(oldName)
		}
		_ = st.RebindName(oldName, np.Name)
	}
	return nil
}

// CommitObservedEdit retains the document opened by the editor as the write
// precondition. The file format never needs to expose concurrency metadata.
func CommitObservedEdit(st store.Storer, original, edited *model.Session) error {
	if original == nil || edited == nil {
		return fmt.Errorf("edit: missing original or edited recipe")
	}
	expected := model.RecipeFromSession(*original)
	revised, err := reviseRecipe(expected, model.RecipeFromSession(*edited))
	if err != nil {
		return err
	}
	repo, ok := st.(model.CheckedRecipeRevisionRepository)
	if !ok {
		return fmt.Errorf("edit repository does not support checked revisions")
	}
	if err := repo.SaveRecipeRevisionChecked(revised, expected); err != nil {
		return err
	}
	if revised.Name != expected.Name {
		return st.RebindName(expected.Name, revised.Name)
	}
	return nil
}

// Edit opens preset JSON in $EDITOR (or nvim).
// For tmux binds: use display-popup so the editor has a TTY; -e defaults to current session in main.
func Edit(st store.Storer, name string, pick func([]string) (string, error)) error {
	var p *model.Session
	var err error
	if name != "" {
		p, err = st.Get(name)
		if err != nil {
			return fmt.Errorf("preset %q: %w", name, err)
		}
	} else {
		names, err := st.ListNames()
		if err != nil {
			return err
		}
		if len(names) == 0 {
			return fmt.Errorf("no presets - freeze one first")
		}
		picked, err := pick(names)
		if err != nil || picked == "" {
			return err
		}
		p, err = st.Get(picked)
		if err != nil {
			return err
		}
	}

	tmp, err := os.CreateTemp("", "gotomux-edit-*.json")
	if err != nil {
		return err
	}
	path := tmp.Name()
	defer os.Remove(path)

	if _, err := tmp.WriteString(Format(p)); err != nil {
		tmp.Close()
		return err
	}
	tmp.Close()

	cmd := editorCommand(path)
	if cmd.Stdin == nil {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("editor: %w", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	np, err := Parse(string(raw))
	if err != nil {
		return fmt.Errorf("parse: %w", err)
	}
	if err := CommitObservedEdit(st, p, np); err != nil {
		return err
	}
	where := "state.db"
	if d, ok := st.(interface{ Dir() string }); ok && d.Dir() != "" {
		where = filepath.Join(d.Dir(), "state.db")
	}
	fmt.Println("saved", np.Name, "->", where)
	return nil
}

func editorCommand(path string) *exec.Cmd {
	ed := os.Getenv("EDITOR")
	if ed == "" {
		ed = os.Getenv("VISUAL")
	}
	if ed == "" {
		ed = "nvim"
	}
	if fields := strings.Fields(ed); len(fields) > 1 {
		return exec.Command(fields[0], append(fields[1:], path)...)
	}
	return exec.Command(ed, path)
}
