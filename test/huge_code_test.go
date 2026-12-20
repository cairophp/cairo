package test

import (
	"bufio"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// needsHugeCode skips where the binary leaves its code where it is: another
// system, pages of another size, transparent huge pages switched off, and a
// build under the address sanitizer.
func needsHugeCode(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("Cairo's code moves onto huge pages on Linux, amd64 and arm64")
	}
	if os.Getpagesize() != 4096 {
		t.Skip("pages of another size than 4 KiB")
	}
	mode, err := os.ReadFile("/sys/kernel/mm/transparent_hugepage/enabled")
	if err != nil || strings.Contains(string(mode), "[never]") {
		t.Skip("transparent huge pages are switched off")
	}
	if sanitized(t) {
		t.Skip("a binary under the address sanitizer keeps its code where it is")
	}
}

// sanitized says whether cairoBin is built with the address sanitizer.
func sanitized(t *testing.T) bool {
	t.Helper()
	f, err := elf.Open(cairoBin)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	symbols, _ := f.Symbols() // none in a stripped binary
	imported, _ := f.DynamicSymbols()
	for _, s := range append(symbols, imported...) {
		if s.Name == "__asan_init" {
			return true
		}
	}
	return false
}

// copyOfBinary writes cairoBin to a new file, piece by piece, and returns
// its path. Where the kernel's cache of a file holds pages as large as what
// was written at once, pieces of 4 KiB leave it no huge page of the file's
// code, so the server moves its code; pieces of 2 MiB may.
func copyOfBinary(t *testing.T, piece int) string {
	t.Helper()
	from, err := os.Open(cairoBin)
	if err != nil {
		t.Fatal(err)
	}
	defer from.Close()
	path := filepath.Join(t.TempDir(), "cairo")
	to, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, piece)
	for {
		n, err := from.Read(buf)
		if n > 0 {
			if _, err := to.Write(buf[:n]); err != nil {
				t.Fatal(err)
			}
		}
		if err != nil {
			break
		}
	}
	if err := to.Close(); err != nil {
		t.Fatal(err)
	}
	real, err := filepath.EvalSymlinks(path) // as /proc/PID/smaps names it
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// code is what a process's /proc/PID/smaps says of the code of the binary
// bin, in kB: how much moved into the process's own memory and how much of
// that is on huge pages, and how much of the file is mapped as huge pages.
// Code that moved sits where it was, after a mapping of its file (the rest
// of its code, or the part of the file before it).
type code struct{ moved, movedHuge, fileHuge int }

func codeOf(t *testing.T, smaps, bin string) code {
	t.Helper()
	var c code
	var kind string // of the mapping whose fields are read: moved, file or none
	var file string // of the last mapping that had one
	for lines := bufio.NewScanner(strings.NewReader(smaps)); lines.Scan(); {
		fields := strings.Fields(lines.Text())
		if len(fields) >= 5 && strings.Contains(fields[0], "-") && len(fields[1]) == 4 {
			// A mapping: its address, permissions, offset, device, inode
			// and path, which an anonymous one has none of, or its name.
			path := strings.Join(fields[5:], " ")
			anonymous := fields[4] == "0" && (path == "" || path == "[anon:cairo code]")
			switch {
			case fields[1] == "r-xp" && anonymous && file == bin:
				kind = "moved"
			case fields[1] == "r-xp" && path == bin:
				kind = "file"
			default:
				kind = ""
			}
			if !anonymous {
				file = path
			}
			continue
		}
		if kind == "" || len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		kb, err := strconv.Atoi(fields[1])
		if err != nil {
			t.Fatal(err)
		}
		switch kind + " " + fields[0] {
		case "moved Size:":
			c.moved += kb
		case "moved AnonHugePages:":
			c.movedHuge += kb
		case "file FilePmdMapped:":
			c.fileHuge += kb
		}
	}
	return c
}

func smapsOf(t *testing.T, pid int) string {
	t.Helper()
	smaps, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/smaps")
	if err != nil {
		t.Fatal(err)
	}
	return string(smaps)
}

// `cairo serve` runs its code from a copy of its own, which the kernel can
// put on huge pages; --huge-pages=false and CAIRO_HUGE_PAGES=off leave the
// code in the binary's file.
func TestServerCodeOnHugePages(t *testing.T) {
	needsHugeCode(t)
	bin := copyOfBinary(t, 4096)
	c := codeOf(t, smapsOf(t, serveWithPages(t, bin, nil, os.Stderr)), bin)
	if c.moved < hugePage>>10 {
		t.Fatalf("%d kB of the server's code moved, want 2 MiB at least", c.moved)
	}
	t.Logf("%d kB of code moved, %d kB of it on huge pages so far", c.moved, c.movedHuge)
	for name, pid := range map[string]int{
		"--huge-pages=false":   serveWithPages(t, bin, nil, os.Stderr, "--huge-pages=false"),
		"CAIRO_HUGE_PAGES=off": serveWithPages(t, bin, []string{"CAIRO_HUGE_PAGES=off"}, os.Stderr),
	} {
		if c := codeOf(t, smapsOf(t, pid), bin); c.moved != 0 {
			t.Errorf("%d kB of the code moved with %s", c.moved, name)
		}
	}
}

// Where the kernel maps the binary's code as huge pages of its file already,
// the server leaves it there.
func TestServerCodeTheKernelHasOnHugePages(t *testing.T) {
	needsHugeCode(t)
	bin := copyOfBinary(t, hugePage)
	c := codeOf(t, smapsOf(t, serveWithPages(t, bin, nil, os.Stderr)), bin)
	if c.fileHuge == 0 {
		t.Skipf("this kernel maps no huge page of the binary's file (%d kB of code moved)", c.moved)
	}
	if c.moved != 0 {
		t.Errorf("%d kB of code moved where the kernel mapped %d kB of the file as huge pages", c.moved, c.fileHuge)
	}
}

// PHP's command line keeps the code where it is: `cairo php`, and the binary
// under the name php, also with a script named serve.
func TestPHPCodeStays(t *testing.T) {
	needsHugeCode(t)
	bin := copyOfBinary(t, 4096)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "serve"), []byte(`<?php echo file_get_contents('/proc/self/smaps');`), 0o644); err != nil {
		t.Fatal(err)
	}
	php := filepath.Join(dir, "php")
	if err := os.Symlink(bin, php); err != nil {
		t.Fatal(err)
	}
	for name, cmd := range map[string]*exec.Cmd{
		"cairo php":          exec.Command(bin, "php", "serve"),
		"php serve (a file)": exec.Command(php, "serve"),
	} {
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c := codeOf(t, string(out), bin); c.moved != 0 {
			t.Errorf("%d kB of the code moved under %s", c.moved, name)
		}
	}
}

// A move that fails after the binary's code is gone puts an exact copy back
// in its place, says so, and the server serves.
func TestServerCodeAfterAFailedMove(t *testing.T) {
	needsHugeCode(t)
	needsNative(t)
	bin := copyOfBinary(t, 4096)
	var log syncBuffer
	pid := serveWithPages(t, bin, []string{"CAIRO_TEST_HUGECODE_FAULT=1"}, &log)
	if !strings.Contains(log.String(), "cairo: the code stays on pages of 4 KiB") {
		t.Errorf("the failure is not in the log:\n%s", log.String())
	}
	// The part that failed was put back as a copy; the other part never moved.
	if c := codeOf(t, smapsOf(t, pid), bin); c.moved == 0 {
		t.Error("the code was not put back as a copy: was the move tried?")
	}
}
