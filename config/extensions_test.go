package config

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestDeclarationOfHooksAndExtensions(t *testing.T) {
	for _, c := range []struct {
		name, yml string
		want      []string
	}{
		{"no hooks", "hooks: false\n", []string{`["hooks",[0],"/app/cairo.yml:1 (hooks)"]`}},
		{"every hook", "hooks: true\n", []string{`["hooks",[255],`}},
		{"nothing said", "hooks:\nthreads: 2\n", []string{`["hooks",[255],`}},
		{"two off", "hooks:\n  curl: false\n  loaded: false\n  sleep: true\n", []string{`["hooks",[111],"/app/cairo.yml:1 (hooks)"]`}},
		{"the lists", `non_blocking:
  - my_ext
  - name: sockets:socket_read
  - {name: redis, per_connection: true}
  - {name: "pdo:oci", concurrent: true}
  - name: other
    concurrent: true
    max: 8
blocking: [snmp, "imap:imap_open"]
`, []string{
			`["nonBlocking",[["my_ext"],false,0,false],"/app/cairo.yml:2 (non_blocking[0])"]`,
			`["nonBlocking",[["sockets:socket_read"],false,0,false],`,
			`["nonBlocking",[["redis"],false,0,true],`,
			`["nonBlocking",[["pdo:oci"],true,0,false],`,
			`["nonBlocking",[["other"],true,8,false],"/app/cairo.yml:6 (non_blocking[4])"]`,
			`["blocking",[["snmp","imap:imap_open"]],"/app/cairo.yml:9 (blocking)"]`,
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, err := Parse("/app/cairo.yml", []byte(c.yml), env(nil))
			if err != nil {
				t.Fatal(err)
			}
			data, _ := json.Marshal(f.Declaration())
			for _, want := range c.want {
				if !strings.Contains(string(data), want) {
					t.Errorf("the declaration lacks %s:\n%s", want, data)
				}
			}
		})
	}
	f, err := Parse("/app/cairo.yml", []byte("threads: 2\n"), env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := json.Marshal(f.Declaration()); strings.Contains(string(data), "ooks") || strings.Contains(string(data), "locking") {
		t.Errorf("a file that says nothing of hooks sets them: %s", data)
	}
}

func TestMistakesInHooksAndExtensions(t *testing.T) {
	for _, c := range []struct{ name, yml, want string }{
		{"hooks", "hooks: none\n", `:1: hooks: want false for none, or a hook's name with true or false per line, got "none"`},
		{"hook", "hooks:\n  mysql: false\n", ":2: hooks.mysql: no such setting (hooks has connect, curl, dns,"},
		{"hook's value", "hooks:\n  curl: off\n", ":2: hooks.curl: want true or false"},
		{"a name", "non_blocking: my_ext\n", ":1: non_blocking: want a list"},
		{"an extension's name", "non_blocking: [my-ext]\n", `:1: non_blocking[0]: want an extension's name,`},
		{"no name", "non_blocking:\n  - concurrent: true\n", `:2: non_blocking[0]: want an extension's name,`},
		{"nothing", "non_blocking:\n  -\n", `:2: non_blocking[0]: want an extension's name,`},
		{"key", "non_blocking:\n  - {name: a, turns: true}\n", ":2: non_blocking[0].turns: no such setting"},
		{"twice", "non_blocking: [redis, Redis]\n", ":1: non_blocking[1]: Redis is listed twice"},
		{"two levels", "non_blocking:\n  - {name: a, concurrent: true, per_connection: true}\n", ":2: non_blocking[0]: per_connection and concurrent are two levels"},
		{"max alone", "non_blocking:\n  - name: a\n    max: 4\n", ":3: non_blocking[0].max: goes with concurrent: true"},
		{"max", "non_blocking:\n  - name: a\n    concurrent: true\n    max: 65\n", ":4: non_blocking[0].max: want 1 to 64"},
		{"blocking", "blocking: [\"a b\"]\n", `:1: blocking[0]: want an extension's name,`},
		{"both", "non_blocking: [redis]\nblocking: [REDIS]\n", ":2: blocking[0]: REDIS is in non_blocking too"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse("/app/cairo.yml", []byte(c.yml), env(nil))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
		})
	}
}

// The file's hooks are the constants of Cairo\Hook, each and all of them.
func TestHookFlagsArePHPs(t *testing.T) {
	source, err := os.ReadFile("../php/hooks.php")
	if err != nil {
		t.Fatal(err)
	}
	php := map[string]int{}
	for _, m := range regexp.MustCompile(`public const ([A-Z]+) = (\d+);`).FindAllStringSubmatch(string(source), -1) {
		if n, _ := strconv.Atoi(m[2]); n != 0 {
			php[strings.ToLower(m[1])] = n
		}
	}
	all := (&Hooks{}).flags()
	for name, flag := range php {
		f, err := Parse("/app/cairo.yml", []byte("hooks:\n  "+name+": false\n"), env(nil))
		if err != nil {
			t.Error(err)
		} else if got := f.Hooks.flags(); got != all&^flag {
			t.Errorf("%s: false gives %d, want %d", name, got, all&^flag)
		}
		all |= flag
	}
	if got := (&Hooks{}).flags(); len(php) == 0 || got != all {
		t.Errorf("all hooks are %d in the file and %d in PHP", got, all)
	}
}
