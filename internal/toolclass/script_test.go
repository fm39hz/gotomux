package toolclass

import "testing"

func TestScriptToolNamesTheScriptNotTheRuntime(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"node", "/home/u/.cache/.bun/bin/pi"}, "pi"},
		{[]string{"/usr/bin/node", "--no-warnings", "/g/node_modules/@earendil-works/pi-coding-agent/dist/cli.js"}, "pi-coding-agent"},
		{[]string{"python3", "-m", "aider.main"}, "aider"},
		{[]string{"python3.12", "/opt/tool/__main__.py"}, "tool"},
		{[]string{"deno", "run", "-A", "/x/agentx.ts"}, "agentx"},
		{[]string{"bun", "x", "omp"}, "omp"},
		{[]string{"/usr/lib/openai-codex/bin/codex", "--yolo"}, "codex"},
		{[]string{"node"}, "node"},
		{nil, ""},
	}
	for _, c := range cases {
		if got := ScriptTool(c.argv); got != c.want {
			t.Errorf("ScriptTool(%q) = %q, want %q", c.argv, got, c.want)
		}
	}
}

func TestClassifyAgents(t *testing.T) {
	t.Cleanup(func() { Configure(nil) })
	for _, bin := range []string{"claude", "codex", "opencode", "pi", "omp", "pi-coding-agent", "my-claude-wrapper"} {
		if Classify(bin) != KindAgent {
			t.Errorf("%s: want agent", bin)
		}
	}
	if Classify("ssh-agent") == KindAgent || Classify("node") == KindAgent {
		t.Error("ssh-agent/node must not be agents")
	}
	if ClassLabel("omp") != "agent" || ClassLabel("pi") != "agent" {
		t.Error("omp and pi share the agent class")
	}
}

func TestConfigureOverridesClassification(t *testing.T) {
	t.Cleanup(func() { Configure(nil) })
	if Classify("mybot") != KindOther {
		t.Fatal("precondition: mybot unknown")
	}
	Configure(map[string][]string{"agent": {"mybot"}, "editor": {"kak"}, "bogus": {"x"}, "files": {"zsh"}})
	if Classify("mybot") != KindAgent || Classify("kak") != KindEditor {
		t.Fatal("config classes not applied")
	}
	if Classify("zsh") != KindShell {
		t.Fatal("a shell must stay a shell")
	}
	for i := 0; i < 50; i++ {
		Configure(map[string][]string{"agent": {"dual"}, "editor": {"dual"}})
		if Classify("dual") != KindEditor {
			t.Fatal("a binary in two classes must resolve the same way every time")
		}
	}
	Configure(nil)
	if Classify("mybot") != KindOther {
		t.Fatal("Configure(nil) must clear overrides")
	}
}
