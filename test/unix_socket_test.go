package test

import (
	"os"
	"os/exec"
	"testing"
)

// PHP's stream functions open a server on a Unix socket and connect to it, in
// a program, in a script and where PHP makes the connection itself. PHP tells
// such a stream from a TCP one by its table of ops, which is Cairo's own.
func TestUnixSocketServer(t *testing.T) {
	const fibers = "listens\n20 answers, the last: answer to 19\nside by side\n"
	for _, c := range []struct{ name, command, scheduler, want string }{
		{"a program", "run", "", fibers},
		{"a script", "php", "", fibers},
		{"no scheduler", "php", "off", "listens\nanswer to plain\nanswer to async\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cmd := exec.Command(cairoBin, c.command, "testdata/unix-socket/server.php")
			cmd.Env = append(os.Environ(), "CAIRO_SCHEDULER="+c.scheduler)
			if out, err := cmd.CombinedOutput(); err != nil || string(out) != c.want {
				t.Errorf("%v, printed %q, want %q", err, out, c.want)
			}
		})
	}
}
