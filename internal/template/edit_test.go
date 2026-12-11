package template

import (
	"strings"
	"testing"

	"github.com/fm39hz/gotomux/internal/model"
)

func TestParseSplitAndLegacyLayout(t *testing.T) {
	a, err := Parse(`{"name":"s","windows":[{"name":"w","split":"even-horizontal","panes":[{},{}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if a.Windows[0].Layout != "even-horizontal" {
		t.Fatalf("%q", a.Windows[0].Layout)
	}
	b, err := Parse(`{"name":"s","windows":[{"name":"w","layout":"tiled","panes":[{},{}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if b.Windows[0].Layout != "tiled" {
		t.Fatalf("legacy %q", b.Windows[0].Layout)
	}
	out := Format(a)
	if !strings.Contains(out, `"split"`) {
		t.Fatalf("want split key: %s", out)
	}
	if strings.Contains(out, `"layout"`) {
		t.Fatalf("must not emit layout key: %s", out)
	}
}

func TestParseClassifiesDump(t *testing.T) {
	raw := `{"name":"s","windows":[{"name":"shell","layout":"4080,158x35,0,0[158x17,0,0,1,158x17,0,18,2]","panes":[{},{}]}]}`
	p, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.Windows[0].Layout != "even-vertical" {
		t.Fatalf("got %q", p.Windows[0].Layout)
	}
	out := Format(p)
	if strings.Contains(out, "4080") || strings.Contains(out, `"layout"`) {
		t.Fatalf("must not emit dump/layout: %s", out)
	}
	if !strings.Contains(out, `"split": "even-vertical"`) {
		t.Fatalf("want split even-vertical: %s", out)
	}
}

// A preset whose name looks like a shape id must keep its cwd, and its panes'
// launch lines must survive an edit round trip.
func TestFormatParseRoundTripsPresetDetails(t *testing.T) {
	for _, name := range []string{"default", "shape-notes", "work"} {
		p := &model.Session{Name: name, Cwd: "/srv/proj", Windows: []model.Window{{
			Name: "editor", Cwd: "/srv/proj",
			Panes: []model.Pane{{Cwd: "/srv/proj", Cmd: "nvim", StartCmd: "nvim -S session.vim"}},
		}}}
		got, err := Parse(Format(p))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.Name != name || got.Cwd != "/srv/proj" {
			t.Fatalf("%s: name/cwd = %q %q", name, got.Name, got.Cwd)
		}
		if pn := got.Windows[0].Panes[0]; pn.StartCmd != "nvim -S session.vim" || pn.Cmd != "nvim" {
			t.Fatalf("%s: pane = %+v", name, pn)
		}
	}
}
