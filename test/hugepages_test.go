package test

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const hugePage = 2 << 20

// canCollapseShared reports whether this kernel makes a huge page of shared
// anonymous memory when asked (MADV_COLLAPSE, Linux 6.1, with transparent
// huge pages not switched off): it asks for one of its own.
func canCollapseShared(t *testing.T) bool {
	t.Helper()
	// A huge page needs an address that is a multiple of its size: room for
	// one is reserved, and the shared memory is mapped at the multiple inside.
	room, err := syscall.Mmap(-1, 0, 2*hugePage, syscall.PROT_NONE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Munmap(room) }()
	at := (uintptr(unsafe.Pointer(&room[0])) + hugePage - 1) &^ (hugePage - 1)
	if _, _, errno := syscall.Syscall6(syscall.SYS_MMAP, at, hugePage, syscall.PROT_READ|syscall.PROT_WRITE,
		syscall.MAP_SHARED|syscall.MAP_ANON|syscall.MAP_FIXED, ^uintptr(0), 0); errno != 0 {
		t.Fatal(errno)
	}
	start := at - uintptr(unsafe.Pointer(&room[0]))
	for i := range room[start : start+hugePage] {
		room[start+uintptr(i)] = 1
	}
	const madvCollapse = 25
	_, _, errno := syscall.Syscall(syscall.SYS_MADVISE, at, hugePage, madvCollapse)
	return errno == 0
}

// startHugePages serves examples/overload and returns the server's process
// id.
func startHugePages(t *testing.T, args ...string) int {
	t.Helper()
	return serveWithPages(t, cairoBin, nil, os.Stderr, args...)
}

// serveWithPages serves examples/overload with the binary bin, env added to
// the test's environment and its output written to log, and returns the
// server's process id once it has answered a request.
func serveWithPages(t *testing.T, bin string, env []string, log io.Writer, args ...string) int {
	t.Helper()
	addr := freeAddr()
	cmd := exec.Command(bin, append([]string{"serve", "../examples/overload/server.php", "--threads", "1"}, args...)...)
	cmd.Env = append(append(os.Environ(), env...), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get("http://" + addr + "/work?name=a&ms=0")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return cmd.Process.Pid
}

// sharedHuge is how much of the process's shared memory is mapped as huge
// pages, in kB.
func sharedHuge(t *testing.T, pid int) int {
	t.Helper()
	f, err := os.Open("/proc/" + strconv.Itoa(pid) + "/smaps_rollup")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		if rest, ok := strings.CutPrefix(lines.Text(), "ShmemPmdMapped:"); ok {
			kb, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(rest), " kB"))
			if err != nil {
				t.Fatal(err)
			}
			return kb
		}
	}
	t.Skip("this kernel does not report ShmemPmdMapped")
	return 0
}

// A server asks the kernel for huge pages for opcache's memory once it is
// in use: within a few seconds a part of the process's shared memory is
// mapped that way. Without the JIT too, where opcache asks for its memory
// with no address and the kernel would put it where no huge page fits.
// --huge-pages=false leaves every page as it was.
func TestOpcacheMemoryOnHugePages(t *testing.T) {
	if os.Getenv("CAIRO_TEST_NO_OPCACHE") != "" {
		t.Skip("a binary without opcache has no shared memory")
	}
	if !canCollapseShared(t) {
		t.Skip("this kernel makes no huge pages of shared memory when asked (before Linux 6.1, or transparent huge pages are off)")
	}
	if sanitized(t) {
		t.Skip("a build under the address sanitizer leaves opcache's memory where the kernel put it (fixedmap.c), which is where no huge page fits")
	}
	noJIT := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(noJIT, []byte("opcache.jit_buffer_size=0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	servers := map[string]int{
		"a server":                 startHugePages(t),
		"a server without the JIT": startHugePages(t, "--php-ini", noJIT),
	}
	off := startHugePages(t, "--huge-pages=false")
	for name, pid := range servers {
		for deadline := time.Now().Add(15 * time.Second); sharedHuge(t, pid) == 0; time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("no shared memory of %s is on huge pages after 15s", name)
			}
		}
	}
	if kb := sharedHuge(t, off); kb != 0 {
		t.Errorf("shared memory on huge pages with --huge-pages=false: %d kB", kb)
	}
}
