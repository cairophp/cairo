package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/cairophp/cairo/phpext"
)

// prover runs the binary that was built with the extensions.
type prover struct {
	bin  string
	dir  string // an empty folder to run in, with no cairo.yml and no php.ini
	exts []phpext.Extension
}

func proveCommand(args []string) error {
	var lock, builtin string
	var p prover
	err := flags("prove", args, func(fs *flag.FlagSet) {
		fs.StringVar(&lock, "lock", "", "the app's cairo.lock")
		fs.StringVar(&p.bin, "bin", "", "the binary that was built")
		fs.StringVar(&builtin, "builtin", "", "the modules of the binary without extensions (php -m)")
	}, &lock, &p.bin, &builtin)
	if err != nil {
		return err
	}
	if p.exts, err = readLock(lock); err != nil {
		return err
	}
	have, err := readModules(builtin)
	if err != nil {
		return fmt.Errorf("the modules of the binary without extensions: %w", err)
	}
	if p.dir, err = os.MkdirTemp("", "cairo-ext-prove-"); err != nil {
		return err
	}
	defer os.RemoveAll(p.dir)
	for _, step := range []func(map[string]bool) error{p.modules, p.info, p.version, p.serve} {
		if err := step(have); err != nil {
			return fmt.Errorf("the binary %s: %w", p.bin, err)
		}
	}
	fmt.Fprintf(os.Stderr, "cairo-ext: %s has the %d extensions and serves with them on 4 threads\n", p.bin, len(p.exts))
	return nil
}

// run runs the binary in the empty folder, with an environment that names
// no other PHP, config or ini file.
func (p prover) run(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, p.bin, args...)
	cmd.Dir = p.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.dir, "TMPDIR=" + os.TempDir()}
	return cmd
}

func (p prover) output(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var stderr bytes.Buffer
	cmd := p.run(ctx, args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// modules: php -m lists the modules of the binary without extensions and
// the extensions, and nothing else.
func (p prover) modules(have map[string]bool) error {
	out, err := p.output("php", "-n", "-m")
	if err != nil {
		return err
	}
	got, err := parseModules(strings.NewReader(out))
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for m := range have {
		want[m] = true
	}
	for _, e := range p.exts {
		want[strings.ToLower(e.Name)] = true
	}
	var missing, extra []string
	for m := range want {
		if !got[m] {
			missing = append(missing, m)
		}
	}
	for m := range got {
		if !want[m] {
			extra = append(extra, m)
		}
	}
	if len(missing)+len(extra) > 0 {
		slices.Sort(missing)
		slices.Sort(extra)
		return fmt.Errorf("php -m lacks %v and has %v besides: an extension registers another name than cairo.lock gives it, or none", missing, extra)
	}
	return nil
}

// info: php --ri answers for each extension.
func (p prover) info(map[string]bool) error {
	for _, e := range p.exts {
		out, err := p.output("php", "-n", "--ri", e.Name)
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) == "" {
			return fmt.Errorf("php --ri %s says nothing", e.Name)
		}
	}
	return nil
}

// version: cairo version names each extension.
func (p prover) version(map[string]bool) error {
	out, err := p.output("version")
	if err != nil {
		return err
	}
	for _, e := range p.exts {
		if !strings.Contains(out, "\n  extension "+e.Name+":") {
			return fmt.Errorf("cairo version does not name the extension %s:\n%s", e.Name, out)
		}
	}
	return nil
}

// serve: a server on 4 PHP threads answers requests that each ask PHP
// for every extension, 8 at a time, so that each thread has started a
// request with them.
func (p prover) serve(map[string]bool) error {
	addr, err := freeAddr()
	if err != nil {
		return err
	}
	site := filepath.Join(p.dir, "site")
	if err := os.Mkdir(site, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(site, "index.php"), []byte(proofPage(p.exts)), 0o644); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := p.run(ctx, "serve", "--threads", "4", "--listen", addr, "--admin-socket", "off", site)
	var logs lockedBuffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	err = askAll(ctx, "http://"+addr+"/", exited)
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-exited:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		<-exited
	}
	if err != nil {
		return fmt.Errorf("cairo serve: %w\n%s", err, logs.String())
	}
	return nil
}

// proofPage answers ok when PHP has every extension. The names are
// identifiers (phpext's check).
func proofPage(exts []phpext.Extension) string {
	names := make([]string, len(exts))
	for i, e := range exts {
		names[i] = "'" + e.Name + "'"
	}
	return "<?php\nforeach ([" + strings.Join(names, ", ") + "] as $name) {\n" +
		"    if (!extension_loaded($name)) {\n        http_response_code(500);\n        exit(\"$name is not loaded\\n\");\n    }\n}\necho \"ok\\n\";\n"
}

// askAll waits for the server to answer, then sends 200 requests, 8 at a
// time, each of which must be answered ok.
func askAll(ctx context.Context, url string, exited <-chan error) error {
	client := &http.Client{Timeout: 10 * time.Second}
	ready := time.NewTicker(100 * time.Millisecond)
	defer ready.Stop()
	for ask(ctx, client, url) != nil {
		select {
		case err := <-exited:
			return fmt.Errorf("it ended before it answered: %v", err)
		case <-ctx.Done():
			return errors.New("it did not answer within its time")
		case <-ready.C:
		}
	}
	errs := make(chan error, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				if err := ask(ctx, client, url); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	return <-errs
}

func ask(ctx context.Context, client *http.Client, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || string(body) != "ok\n" {
		return fmt.Errorf("it answered %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// freeAddr is an address on the loopback that nobody listens on now.
func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

// lockedBuffer keeps what the server writes, up to 64 KiB, for an error.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := 64<<10 - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
