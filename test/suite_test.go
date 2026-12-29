package test

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var (
	httpAddr string
	grpcAddr string
	cairoBin string // the binary built for this test run
	suitePid int    // the server that serveGreeter starts
)

func TestMain(m *testing.M) {
	flag.Parse()
	code, err := run(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "e2e setup:", err)
		os.Exit(1)
	}
	os.Exit(code)
}

func run(m *testing.M) (int, error) {
	if flag.Lookup("test.list").Value.String() != "" {
		return m.Run(), nil // no test runs
	}
	dir, err := os.MkdirTemp("", "cairo-e2e-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)
	if cairoBin = os.Getenv(partOf); cairoBin == "" {
		if cairoBin, err = suiteBinary(dir); err != nil {
			return 0, err
		}
		if tests, n := partsOf(); n > 1 {
			return runParts(dir, tests, n)
		}
	}
	stop, err := serveGreeter()
	if err != nil {
		return 0, err
	}
	defer stop()
	return m.Run(), nil
}

// suiteBinary is the cairo that the tests start: the one that CAIRO_TEST_BIN
// names, or one that is built here.
func suiteBinary(dir string) (string, error) {
	bin := filepath.Join(dir, "cairo")
	var err error
	if prebuilt := os.Getenv("CAIRO_TEST_BIN"); prebuilt != "" {
		// A binary built elsewhere, such as the static one (Dockerfile.static).
		bin, err = filepath.Abs(prebuilt)
	} else {
		err = buildCairo(bin)
	}
	if err != nil || os.Getenv("CAIRO_TEST_MOVED_CODE") == "" {
		return bin, err
	}
	// A copy that the kernel has no huge page of the file of, so the servers
	// of the suite run code that moved (huge_code_moved_test.go).
	moved := filepath.Join(dir, "moved", "cairo")
	if err := os.Mkdir(filepath.Dir(moved), 0o755); err != nil {
		return "", err
	}
	if err := inPieces(bin, moved, 4096); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(moved)
}

func buildCairo(bin string) error {
	// examplefuncs is for the native functions of the tests (native_test.go).
	// CAIRO_TEST_RUST adds those written in Rust (native_rust_test.go), whose
	// library cargo builds first.
	tags, env := "examplefuncs", os.Environ()
	if os.Getenv("CAIRO_TEST_RUST") != "" {
		target, err := filepath.Abs("testdata/rustfuncs/target")
		if err != nil {
			return err
		}
		lib := exec.Command("../scripts/rust-lib.sh", "testdata/rustfuncs", target)
		lib.Stdout, lib.Stderr = os.Stderr, os.Stderr
		if err := lib.Run(); err != nil {
			return fmt.Errorf("build the Rust functions of the tests: %w", err)
		}
		// cmd/cairo/rust.go links the library; the linker is told where it is.
		tags += ",rust"
		env = append(env, "CGO_LDFLAGS="+os.Getenv("CGO_LDFLAGS")+" -L"+target)
	}
	build := exec.Command("go", "build", "-tags", tags, "-o", bin, "../cmd/cairo")
	build.Env = env
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build cairo: %w", err)
	}
	return nil
}

// serveGreeter starts examples/greeter on one PHP thread, which the tests
// that start no server of their own ask.
func serveGreeter() (stop func(), err error) {
	httpAddr, grpcAddr = freeAddr(), freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/greeter/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+httpAddr, "CAIRO_GRPC="+grpcAddr)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	suitePid = cmd.Process.Pid
	stop = func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	}
	for _, addr := range []string{httpAddr, grpcAddr} {
		if err := waitFor(addr, 10*time.Second); err != nil {
			stop()
			return nil, err
		}
	}
	return stop, nil
}
