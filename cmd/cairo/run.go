package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/cairophp/cairo/internal/core"
)

// runCommand is `cairo run`: any PHP file as a program, which runs once,
// whether it is a script or starts servers, and a folder as a site. PHP's own
// options that run no file are its command line's.
func runCommand(args []string) error {
	if i := slices.Index(args, "-"); i == 0 {
		args = slices.Replace(slices.Clone(args), i, i+1, "--") // PHP's word for the script on standard input
	}
	if phpOnly(args) || len(args) == 0 && nothingToServe() && scriptOnStdin(os.Stdin) {
		if status := php(args, true); status != 0 {
			return exitError{status, &core.MainStatus{Status: status}}
		}
		return nil
	}
	return serve(args, true)
}

// phpOnly says whether args ask for what never starts a server: -r, -l, -i,
// -m, -v, --ini, --ri, or a script on standard input ("--").
func phpOnly(args []string) bool {
	p := phpArguments{}
	rest, _, err := p.options(args)
	return err == nil && (p.started || p.run.Mode == core.CLILint || (len(args) > len(rest) && args[len(args)-len(rest)-1] == "--"))
}

// nothingToServe says whether the directory has no file that `cairo run`
// takes when none is named.
func nothingToServe() bool {
	for _, name := range []string{"server.php", "cairo.yml"} {
		if _, err := os.Stat(name); err == nil {
			return false
		}
	}
	return true
}

// usesApp finds a file of `cairo serve`: one that declares a Cairo\App. The
// tokenizer of php/declares.php would say it better, but only a PHP that has
// started has it, as one or the other.
var usesApp = regexp.MustCompile(`(?m)^\s*use\s+\\?Cairo\\(App\b|\{[^}]*\bApp\b)|\bnew\s+\\?Cairo\\App\b`)

// makesServers finds a file that `cairo serve` would take for a script of a
// site: one that makes its servers itself.
var makesServers = regexp.MustCompile(`(?m)^\s*use\s+\\?Cairo\\(Http|Grpc)\\(Server\b|\{[^}]*\bServer\b)|\bnew\s+\\?(Cairo\\)?(Http|Grpc)\\Server\b`)

// isProgram says whether `cairo run` (asked) runs file once, as a program: a
// folder is a site, and a file that declares a Cairo\App is served as
// `cairo serve` does.
func isProgram(asked bool, file string) (bool, error) {
	info, err := os.Stat(file)
	if err != nil || info.IsDir() {
		return false, err
	}
	code, err := os.ReadFile(file)
	if err != nil || usesApp.Match(code) {
		return false, err
	}
	if !asked && makesServers.Match(code) {
		return false, fmt.Errorf("%s makes its own servers: start it with `cairo run`", file)
	}
	return asked, nil
}

// alone says whether a program's own thread answers its requests: there is
// one thread for them (--threads, else cairo.yml's threads), in fiber mode.
func (p project) alone(threads int) bool {
	if p.file == nil {
		return threads == 1
	}
	if threads == 0 && p.file.Threads != nil {
		threads = int(*p.file.Threads)
	}
	return threads == 1 && (p.file.App.Mode == "" || p.file.App.Mode == "fibers")
}

// ended is how the command ends for err: a program's status is its own.
func ended(err error) error {
	var program *core.MainStatus
	if !errors.As(err, &program) {
		return err
	}
	if program.Status == 0 {
		return nil
	}
	return exitError{program.Status, program}
}

// fileAndArguments reads the flags. A program's stand before its file, and
// what follows the file is the program's own.
func fileAndArguments(fs *flag.FlagSet, args []string, program bool) (string, []string, error) {
	if !program {
		file, err := oneArgument(fs, args)
		return file, nil, err
	}
	args = slices.Clone(args)
	for i, arg := range args { // PHP's -dname=value in one argument
		if strings.HasPrefix(arg, "-d") && strings.Contains(arg, "=") && arg[2] != '=' {
			args[i] = "-d=" + arg[2:]
		} else if info, err := os.Stat(arg); err == nil && info.Mode().IsRegular() && (i == 0 || !strings.HasPrefix(args[i-1], "-")) {
			break
		}
	}
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	if fs.NArg() == 0 {
		return "", nil, nil
	}
	return fs.Arg(0), fs.Args()[1:], nil
}

// defineFlag is PHP's -d: a line of php.ini each.
type defineFlag string

func (d *defineFlag) String() string { return string(*d) }
func (d *defineFlag) Set(v string) error {
	if v == "" {
		return errors.New("a setting's name and value")
	}
	*d += defineFlag(phpDefine(v))
	return nil
}
