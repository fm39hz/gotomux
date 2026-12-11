package picker

import (
	"context"
	"os"
	"os/exec"
	"sync"
	"testing"

	"github.com/fm39hz/gotomux/internal/config"
	"github.com/fm39hz/gotomux/internal/project"
	"github.com/fm39hz/gotomux/internal/store"
	"github.com/fm39hz/gotomux/internal/tmux"
	"github.com/fm39hz/gotomux/internal/zoxide"
)

func BenchmarkReadyNoZoxide(b *testing.B) {
	for i := 0; i < b.N; i++ {
		ctl, err := tmux.New()
		if err != nil {
			b.Fatal(err)
		}
		st, err := benchStore(b)
		if err != nil {
			b.Fatal(err)
		}
		cwd, _ := os.Getwd()
		root := project.FindProjectRoot(cwd)
		name := project.SessionName(root)
		var cache sourceCache
		cache.zoxSt = st
		cache.zoxMu = &sync.Mutex{}
		_ = snapshotAll(defaultSources(ctl, st, name, root, &cache))
		st.Close()
	}
}

func BenchmarkReadyWithZoxide(b *testing.B) {
	for i := 0; i < b.N; i++ {
		ctl, err := tmux.New()
		if err != nil {
			b.Fatal(err)
		}
		st, err := benchStore(b)
		if err != nil {
			b.Fatal(err)
		}
		cwd, _ := os.Getwd()
		root := project.FindProjectRoot(cwd)
		name := project.SessionName(root)
		var cache sourceCache
		cache.zoxSt = st
		cache.zoxMu = &sync.Mutex{}
		_ = snapshotAll(defaultSources(ctl, st, name, root, &cache))
		_ = ZoxRowsToItems(zoxide.Rows(zoxideList(&cache)))
		st.Close()
	}
}

func BenchmarkOpenStore(b *testing.B) {
	for i := 0; i < b.N; i++ {
		st, err := benchStore(b)
		if err != nil {
			b.Fatal(err)
		}
		st.Close()
	}
}

func BenchmarkListLive(b *testing.B) {
	ctl, err := tmux.New()
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ctl.ListLive(context.Background()); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHasSession(b *testing.B) {
	ctl, err := tmux.New()
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = ctl.Has(context.Background(), "tmuxproject")
	}
}

func BenchmarkConnectExisting(b *testing.B) {
	if os.Getenv("TMUX") == "" {
		b.Skip("need TMUX for switch")
	}
	ctl, err := tmux.New()
	if err != nil {
		b.Fatal(err)
	}
	_ = ctl.Connect(context.Background(), "tmuxproject", "")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := ctl.Connect(context.Background(), "tmuxproject", ""); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLoadPresetDetached(b *testing.B) {
	ctl, err := tmux.New()
	if err != nil {
		b.Fatal(err)
	}
	st, err := benchStore(b)
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	names, err := st.ListNames()
	if err != nil || len(names) == 0 {
		b.Skip("no presets")
	}
	src, err := st.Get(names[0])
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		p := *src
		p.Name = "tp-bench-load"
		_ = ctl.Kill(context.Background(), p.Name)
		b.StartTimer()
		if err := ctl.Load(context.Background(), &p); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		_ = ctl.Kill(context.Background(), p.Name)
	}
}

func BenchmarkSeshConnectExisting(b *testing.B) {
	if os.Getenv("TMUX") == "" {
		b.Skip("need TMUX")
	}
	// warm
	_ = exec.Command("sesh", "connect", "tmuxproject").Run()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := exec.Command("sesh", "connect", "tmuxproject").Run(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBashDataCollect(b *testing.B) {
	script := `
get_data() {
  echo "[Create: x]"
  tmux ls -F "[Active] #{session_name}: #{session_windows} windows" 2>/dev/null
  [ -d "$HOME/.config/tmuxp" ] && fd -e json . "$HOME/.config/tmuxp" --exec-batch basename -s .json 2>/dev/null | sed 's/^/[Preset] /'
  zoxide query -l | sed 's/^/[Zoxide] /'
}
get_data | awk 'BEGIN{} {print}' >/dev/null
`
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		cmd := exec.Command("bash", "-c", script)
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("%v %s", err, out)
		}
	}
}

func BenchmarkTmuxpLoadDetached(b *testing.B) {
	// pick first tmuxp json if any
	dir := os.Getenv("HOME") + "/.config/tmuxp"
	ents, err := os.ReadDir(dir)
	if err != nil {
		b.Skip(err.Error())
	}
	var file string
	for _, e := range ents {
		if !e.IsDir() && len(e.Name()) > 5 && e.Name()[len(e.Name())-5:] == ".json" {
			file = dir + "/" + e.Name()
			break
		}
	}
	if file == "" {
		b.Skip("no tmuxp json")
	}
	name := "tp-bench-tmuxp"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		_ = exec.Command("tmux", "kill-session", "-t", name).Run()
		b.StartTimer()
		// tmuxp load uses config name; use file path
		cmd := exec.Command("tmuxp", "load", "-d", "-y", file)
		// force session name? tmuxp uses name inside json - kill whatever
		if out, err := cmd.CombinedOutput(); err != nil {
			b.Fatalf("%v %s", err, out)
		}
		b.StopTimer()
		// kill all sessions that might have been created - aggressive cleanup via list
		_ = exec.Command("tmux", "kill-session", "-t", name).Run()
		// also try basename
		base := file[len(dir)+1:]
		base = base[:len(base)-5]
		_ = exec.Command("tmux", "kill-session", "-t", base).Run()
	}
}

// benchStore opens a store in a data dir private to this benchmark. store.Open()
// used the real data dir: `make bench` touched the developer's state.db, and in
// CI the head run migrated the shared database so the base run (an older
// schema) refused to open it.
func benchStore(b *testing.B) (*store.Store, error) {
	b.Helper()
	// One dir per benchmark run, reused across its iterations, so the loop
	// measures opening an existing database as it did before.
	dir, ok := benchDirs.Load(b)
	if !ok {
		dir = b.TempDir()
		benchDirs.Store(b, dir)
		b.Cleanup(func() { benchDirs.Delete(b) })
	}
	return store.OpenWithConfig(&config.Config{DataDir: dir.(string)})
}

var benchDirs sync.Map
