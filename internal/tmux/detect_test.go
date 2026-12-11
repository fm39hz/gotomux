package tmux

import "testing"

// Measured: a pane running the pi agent reports `node` to tmux and in
// /proc/<pid>/comm, both when pi is the pane's start command and when it was
// typed in a shell. Freeze recorded "node" and lost the tool.
func TestDetectPaneCmdUnwrapsInterpreters(t *testing.T) {
	argv := map[int32][]string{
		20: {"node", "/home/u/.cache/.bun/bin/pi"},
		31: {"node", "/srv/app/server.js"},
	}
	saved := procCmdline
	procCmdline = func(pid int32) []string { return argv[pid] }
	t.Cleanup(func() { procCmdline = saved })

	procs := &procIndex{
		children: map[int32][]int32{10: {20}, 30: {31}},
		comm:     map[int32]string{10: "fish", 20: "node", 30: "fish", 31: "node"},
		exe:      map[int32]string{},
	}
	cases := []struct {
		name, cur, start string
		pid              int32
		want             string
	}{
		{"started as pane command", "node", "pi", 20, "pi"},
		{"typed in a shell", "node", "fish", 10, "pi"},
		{"plain node program", "node", "fish", 30, "server"},
		{"real binary", "codex", "fish", 0, "codex"},
	}
	for _, c := range cases {
		if got := detectPaneCmd(c.cur, c.start, c.pid, procs); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
