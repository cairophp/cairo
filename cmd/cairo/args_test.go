package main

import (
	"flag"
	"io"
	"testing"
)

func TestOneArgument(t *testing.T) {
	cases := []struct {
		args    []string
		file    string
		threads int
		listen  string
		watch   bool
		fails   bool
	}{
		{args: nil},
		{args: []string{"app.php"}, file: "app.php"},
		{args: []string{"app.php", "--threads", "2", "--listen", ":1"}, file: "app.php", threads: 2, listen: ":1"},
		{args: []string{"--threads", "2", "app.php"}, file: "app.php", threads: 2},
		{args: []string{"--threads", "2", "app.php", "--listen", ":1"}, file: "app.php", threads: 2, listen: ":1"},
		{args: []string{"--watch", "app.php", "-threads=3"}, file: "app.php", threads: 3, watch: true},
		{args: []string{"--threads", "2", "--", "-app.php"}, file: "-app.php", threads: 2},
		{args: []string{"--", "app.php", "--threads"}, fails: true},
		{args: []string{"a.php", "b.php"}, fails: true},
		{args: []string{"a.php", "--threads", "2", "b.php"}, fails: true},
		{args: []string{"a.php", "--", "b.php"}, fails: true},
		{args: []string{"a.php", "--no-such-flag"}, fails: true},
	}
	for _, c := range cases {
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		threads := fs.Int("threads", 0, "")
		listen := fs.String("listen", "", "")
		watch := fs.Bool("watch", false, "")
		file, err := oneArgument(fs, c.args)
		if (err != nil) != c.fails {
			t.Errorf("%q: err = %v, want a failure: %v", c.args, err, c.fails)
			continue
		}
		if err == nil && (file != c.file || *threads != c.threads || *listen != c.listen || *watch != c.watch) {
			t.Errorf("%q: file %q, threads %d, listen %q, watch %v", c.args, file, *threads, *listen, *watch)
		}
	}
}
