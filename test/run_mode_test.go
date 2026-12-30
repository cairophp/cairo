package test

import (
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// `cairo run --mode`: how the servers of a program run their requests, and
// what PHP_SAPI is in the program and in its handlers.

const modeProgram = "testdata/run/mode/server.php"

func TestRunMode(t *testing.T) {
	isolated := cairoYML(t, "app:\n  mode: isolated\n")
	cases := map[string]struct {
		args []string
		env  []string
		mode string
	}{
		"no flag":                       {args: []string{"--threads", "3"}, mode: "fibers"},
		"no flag, one thread":           {args: []string{"--threads", "1"}, mode: "fibers"},
		"one thread, no opcache":        {args: []string{"--threads", "1", "-d", "opcache.enable=0"}, mode: "fibers"},
		"fiber":                         {args: []string{"--mode", "fiber", "--threads", "3"}, mode: "fibers"},
		"isolated":                      {args: []string{"--mode", "isolated", "--threads", "3"}, mode: "isolated"},
		"isolated, one thread":          {args: []string{"--mode=isolated", "--threads", "1"}, mode: "isolated"},
		"classic":                       {args: []string{"--mode", "classic", "--threads", "3"}, mode: "classic"},
		"cairo.yml":                     {args: []string{"--config", isolated, "--threads", "2"}, mode: "isolated"},
		"the flag before cairo.yml":     {args: []string{"--config", isolated, "--mode", "fiber", "--threads", "2"}, mode: "fibers"},
		"the code asks for the same":    {args: []string{"--mode", "classic", "--threads", "2"}, env: []string{"MODE_IN_CODE=classic"}, mode: "classic"},
		"cairo.yml and the code agree":  {args: []string{"--config", isolated, "--threads", "2"}, env: []string{"MODE_IN_CODE=isolated"}, mode: "isolated"},
		"the code alone names the mode": {args: []string{"--threads", "2"}, env: []string{"MODE_IN_CODE=isolated"}, mode: "isolated"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := serveProgram(t, "", append(c.args, modeProgram), c.env...)
			want := c.mode + ", cairo cairo, cairo cairo, cairo"
			var all sync.WaitGroup
			for range 8 {
				all.Add(1)
				go func() {
					defer all.Done()
					if status, body := getBody(t, "http://"+p.addr+"/"); status != 200 || body != want {
						t.Errorf("status %d, %q, want %q", status, body, want)
					}
				}()
			}
			all.Wait()
			waitUntil(t, "the end of the program's task", func() bool { return strings.Contains(p.out.String(), "task") })
			p.ended(p.stop(), 0, "top: cli cli\ntask 1: cli cli\nafter: cli cli\nshutdown: cli cli\n")
		})
	}
}

func TestRunModeServesAFileOrAFolder(t *testing.T) {
	for name, path := range map[string]string{"a file that makes no servers": "testdata/run/mode/site/index.php", "a folder": "testdata/run/mode/site"} {
		t.Run(name, func(t *testing.T) {
			addr := freeAddr()
			p := runProgram(t, "", []string{"--mode", "classic", "--listen", addr, "--threads", "1", path})
			p.listens(addr)
			for _, q := range []string{"1", "2"} { // each a fresh PHP: the function is declared again
				if status, body := getBody(t, "http://"+addr+"/?q="+q); status != 200 || body != "cairo "+q {
					t.Fatalf("status %d, %q", status, body)
				}
			}
			if status := p.stop(); status != 0 {
				t.Fatalf("exit status %d\n%s", status, p.logs.String())
			}
		})
	}
}

func TestRunModeRefuses(t *testing.T) {
	isolated := cairoYML(t, "app:\n  mode: isolated\n")
	cases := map[string]struct {
		args []string
		env  []string
		want []string
	}{
		"no such mode":                {args: []string{"--mode", "fast", modeProgram}, want: []string{"fiber, isolated or classic"}},
		"the code sets another":       {args: []string{"--mode", "classic", modeProgram}, env: []string{"MODE_IN_CODE=isolated"}, want: []string{"concurrency() is set in --mode and in ", "server.php:15"}},
		"cairo.yml sets another":      {args: []string{"--config", isolated, modeProgram}, env: []string{"MODE_IN_CODE=classic"}, want: []string{"cairo.yml:2 (app.mode) and in ", "server.php:15"}},
		"a folder in isolated mode":   {args: []string{"--mode", "isolated", "testdata/run/mode/site"}, want: []string{"--mode isolated is for a file that makes its servers"}},
		"scripts() in fiber mode":     {args: []string{"testdata/run/mode/scripts.php"}, want: []string{"scripts() needs classic mode (cairo run --mode classic, "}},
		"scripts() in isolated mode":  {args: []string{"--mode", "isolated", "testdata/run/mode/scripts.php"}, want: []string{"scripts() needs classic mode (cairo run --mode classic, "}},
		"an option behind the folder": {args: []string{"testdata/run/mode/site", "--threads", "2"}, want: []string{"--threads stands before it"}},
		"arguments of a served file":  {args: []string{"--mode", "classic", "testdata/run/mode/site/index.php", "a"}, want: []string{"takes no arguments"}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := runProgram(t, "", c.args, c.env...)
			if status := p.end(); status == 0 {
				t.Error("exit status 0")
			}
			for _, want := range c.want {
				if !strings.Contains(p.logs.String(), want) {
					t.Errorf("no %q in:\n%s", want, p.logs.String())
				}
			}
			if strings.Contains(p.out.String(), filepath.Base(modeProgram)) {
				t.Errorf("the program ran:\n%s", p.out.String())
			}
		})
	}
}
