package main

import (
	"flag"
	"io"
	"slices"
	"testing"
)

// PHP's -dname=value is an option of cairo run before the file, whatever
// flag stands before the file, and the program's own argument behind it.
func TestDefinesStandBeforeTheFile(t *testing.T) {
	for _, c := range []struct {
		args, rest []string
		defines    string
	}{
		{[]string{"-dprecision=5", "job.php", "-dfoo=1"}, []string{"-dfoo=1"}, "precision=5\n"},
		{[]string{"-d", "precision=5", "job.php", "-d", "a=b"}, []string{"-d", "a=b"}, "precision=5\n"},
		{[]string{"--watch", "job.php", "-dfoo=1"}, []string{"-dfoo=1"}, ""},
		{[]string{"--mode=classic", "-dprecision=5", "job.php", "-dfoo=1"}, []string{"-dfoo=1"}, "precision=5\n"},
		{[]string{"--threads", "4", "job.php", "x", "-dfoo=1"}, []string{"x", "-dfoo=1"}, ""},
		{[]string{"-drain=5s", "job.php"}, nil, ""},
	} {
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.Bool("watch", false, "")
		fs.Int("threads", 0, "")
		fs.String("mode", "", "")
		fs.Duration("drain", 0, "")
		var defines defineFlag
		fs.Var(&defines, "d", "")
		file, rest, err := fileAndArguments(fs, c.args, true)
		if err != nil || file != "job.php" || !slices.Equal(rest, c.rest) || string(defines) != c.defines {
			t.Errorf("%q: file %q, arguments %q, settings %q, %v", c.args, file, rest, defines, err)
		}
	}
}
