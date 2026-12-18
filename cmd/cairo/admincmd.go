package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/cairophp/cairo/admin"
)

// adminCommand speaks to the admin API of the server of the app in the
// current directory (its cairo.yml), or of the socket --socket names: what
// the CLI runs in a container, where the socket is.
func adminCommand(args []string) error {
	fs := flag.NewFlagSet("admin", flag.ContinueOnError)
	socket := fs.String("socket", "", "the admin socket (default: the one of the cairo.yml in the current directory)")
	follow := fs.Bool("f", false, "logs: go on with the new lines")
	var what string
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		what, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *socket == "" {
		proj, err := ownProject()
		if err != nil {
			return err
		}
		if proj.file == nil {
			return errors.New("admin: no cairo.yml here; name the socket with --socket")
		}
		if *socket = proj.adminSocket("", ""); *socket == "" {
			return errors.New("admin: cairo.yml turns the admin API off (admin.socket: false)")
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	c := admin.Dial(*socket)
	if what == "logs" {
		var out io.Writer = os.Stdout
		if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
			out = admin.Printable(out)
		}
		return c.Logs(ctx, *follow, out)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var v any
	var err error
	switch what {
	case "info":
		v, err = c.Info(ctx)
	case "stats":
		v, err = c.Stats(ctx)
	case "config":
		v, err = c.Config(ctx)
	case "reload":
		err = c.Reload(ctx)
	case "drain":
		err = c.Drain(ctx)
	case "stop":
		err = c.Stop(ctx)
	default:
		return fmt.Errorf("admin: want info, stats, config, reload, drain, stop or logs, got %q", what)
	}
	if err != nil || v == nil {
		return err
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	return out.Encode(v)
}
