package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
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
var usesApp = regexp.MustCompile(`(?m)(?:^|;|<\?php)\s*use\s+\\?Cairo\\(App\b|\{[^}]*\bApp\b)|\bnew\s+\\?Cairo\\App\b`)

// makesServers finds a file that makes its servers itself: a program for
// `cairo serve` too, which is what an image starts with no file named, and not
// a script that each request runs.
var makesServers = regexp.MustCompile(`(?m)(?:^|;|<\?php)\s*use\s+\\?Cairo\\(Http|Grpc)\\(Server\b|\{[^}]*\bServer\b)|\bnew\s+\\?(Cairo\\)?(Http|Grpc)\\Server\b`)

// isProgram says whether file runs once, as a program: any file for `cairo
// run` (asked), and one that makes its servers for `cairo serve`. A folder is
// a site, and a file that declares a Cairo\App is served as it always was.
func isProgram(asked bool, file string) (bool, error) {
	info, err := os.Stat(file)
	if err != nil || info.IsDir() {
		return false, err
	}
	code, err := os.ReadFile(file)
	if err != nil || usesApp.Match(code) {
		return false, err
	}
	return asked || makesServers.Match(code), nil
}

// noArguments refuses what follows a folder, or a script that each request
// runs: nobody would read it, and most often it is an option of cairo run.
func noArguments(file string, script []string) error {
	if code, err := os.ReadFile(file); err == nil && usesApp.Match(code) {
		return nil
	}
	return fmt.Errorf("%s is served to each request and takes no arguments: %s stands before it, if it is an option of cairo run", file, script[0])
}

// noScheduler says whether the user wants no Cairo scheduler around a script:
// one that brings its own event loop for fibers.
func noScheduler() bool { return os.Getenv("CAIRO_SCHEDULER") == "off" }

// withoutScheduler runs the script of `cairo run` as PHP's own command line
// does. What only a program or its servers have is refused instead of being
// without effect.
func withoutScheduler(fs *flag.FlagSet, script core.CLI) error {
	file := script.Args[0]
	if code, err := os.ReadFile(file); err != nil {
		return err
	} else if makesServers.Match(code) {
		return fmt.Errorf("CAIRO_SCHEDULER=off is for a script: %s makes servers, whose requests are the scheduler's", file)
	}
	var refused error
	fs.Visit(func(f *flag.Flag) {
		if !slices.Contains([]string{"config", "php-ini", "d"}, f.Name) {
			refused = fmt.Errorf("--%s has no effect with CAIRO_SCHEDULER=off, which runs the script as PHP's command line does", f.Name)
		}
	})
	if refused != nil {
		return refused
	}
	script.Mode, script.Logger = core.CLIFile, slog.New(slog.NewTextHandler(os.Stderr, nil))
	status, err := core.RunCLI(script)
	finishTLS(context.Background())
	if err == nil && status != 0 {
		err = exitError{status, &core.MainStatus{Status: status}}
	}
	return err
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
	args = joinedDefines(fs, args)
	if err := fs.Parse(args); err != nil {
		return "", nil, err
	}
	if fs.NArg() == 0 {
		return "", nil, nil
	}
	return fs.Arg(0), fs.Args()[1:], nil
}

// joinedDefines is args with PHP's -dname=value, in one argument, as the flag
// package reads it: of the flags alone, which end where the file's name is.
// What follows is the program's own.
func joinedDefines(fs *flag.FlagSet, args []string) []string {
	args = slices.Clone(args)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if len(arg) < 2 || arg[0] != '-' || arg == "--" {
			break
		}
		name, _, joined := strings.Cut(strings.TrimPrefix(arg[1:], "-"), "=")
		if joined && strings.HasPrefix(arg, "-d") && fs.Lookup(name) == nil {
			args[i] = "-d=" + arg[2:]
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			break // Parse says so
		}
		if on, ok := f.Value.(interface{ IsBoolFlag() bool }); !joined && (!ok || !on.IsBoolFlag()) {
			i++ // its value
		}
	}
	return args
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
