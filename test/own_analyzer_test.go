package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// What own.h cannot have the compiler refuse is a pointer that code borrowed
// from a place and kept for longer than the place held its value: the
// compiler does not follow a pointer. GCC's analyzer does, inside a file and
// without running it, once it is told that PHP's allocator is an allocator
// (testdata/own-ext/analyzer_model.h). The classes below are its memory
// faults; what else it reports (a descriptor it takes for leaked, a pointer
// that may be NULL) is not this test's.
var memoryFaults = []string{
	"use-after-free", "double-free", "out-of-bounds", "free-of-non-heap",
	"mismatching-deallocation", "use-of-pointer-in-stale-stack-frame",
}

// analyzer returns a GCC whose analyzer knows these classes (13 and newer)
// and the flags that every run takes, or skips the test.
func analyzer(t *testing.T) (gcc string, flags []string) {
	t.Helper()
	_, includes := phpIncludes(t)
	gcc, err := exec.LookPath("gcc")
	if err != nil {
		t.Skip("no gcc")
	}
	out, err := exec.Command(gcc, "-dumpversion").Output()
	major, _, _ := strings.Cut(strings.TrimSpace(string(out)), ".")
	if n, convErr := strconv.Atoi(major); err != nil || convErr != nil || n < 13 {
		t.Skipf("gcc %s: its analyzer is older than the one this test was written against (13)", strings.TrimSpace(string(out)))
	}
	model, err := filepath.Abs("testdata/own-ext/analyzer_model.h")
	if err != nil {
		t.Fatal(err)
	}
	// Not optimized: the analyzer reads the code as it was written.
	flags = append([]string{"-D_GNU_SOURCE", "-O0", "-fanalyzer", "-fno-analyzer-state-merge", "-c", "-o", os.DevNull, "-include", model}, includes...)
	return gcc, flags
}

// faultsIn runs the analyzer over one file and returns the memory faults it
// reports, each with the line that names it.
func faultsIn(t *testing.T, gcc string, flags []string, file string) []string {
	t.Helper()
	out, _ := compilerOutput(gcc, append(flags, file)...)
	if strings.Contains(string(out), " error: ") {
		t.Errorf("%s does not compile for the analyzer:\n%s", file, out)
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		for _, class := range memoryFaults {
			if strings.Contains(line, "[-Wanalyzer-"+class+"]") {
				found = append(found, line)
			}
		}
	}
	return found
}

// Each file of testdata/own-ext/analyzed is code on the layer that both
// compilers accept and that is wrong: it reads or writes through a pointer
// of its own after the place it came from let go, or past what it was
// given. The analyzer has to name each one, or its silence about Cairo's
// own files below would say nothing.
func TestTheAnalyzerFindsWhatTheCompilerAccepts(t *testing.T) {
	gcc, flags := analyzer(t)
	files, err := filepath.Glob("testdata/own-ext/analyzed/*.c")
	if err != nil || len(files) == 0 {
		t.Fatalf("no files to analyze: %v", err)
	}
	cc, includes := phpIncludes(t)
	for _, file := range files {
		if out, err := exec.Command(cc, append([]string{"-O2", "-c", "-o", os.DevNull, file}, includes...)...).CombinedOutput(); err != nil {
			t.Errorf("%s is to show what the compiler accepts, and does not compile:\n%s", file, out)
			continue
		}
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(string(source), "\n")
		want, said := strings.CutPrefix(first, "// found: ")
		if !said {
			t.Fatalf("%s does not begin with what the analyzer finds in it", file)
		}
		found := strings.Join(faultsIn(t, gcc, flags, file), "\n")
		if !strings.Contains(found, "[-Wanalyzer-"+want+"]") {
			t.Errorf("the analyzer finds no %s in %s:\n%s", want, file, found)
		}
	}
}

// And it finds none of them in the C of Cairo that is on the layer.
func TestTheAnalyzerFindsNoMemoryFaultOnTheLayer(t *testing.T) {
	gcc, flags := analyzer(t)
	var all sync.WaitGroup
	// As many compilers at a time as the machine has CPUs: one holds
	// hundreds of megabytes while it analyzes, and every file at once is
	// all of them at their largest where the CPUs are busy.
	turn := make(chan struct{}, runtime.NumCPU())
	analyzed := 0
	for _, pkg := range []string{"../internal/core", "../internal/sapi"} {
		files := onTheLayer(t, pkg)
		if len(files) == 0 {
			continue
		}
		analyzed += len(files)
		own := append(append([]string{}, flags...), cgoFlags(t, pkg)...)
		for _, file := range files {
			all.Add(1)
			go func() {
				defer all.Done()
				turn <- struct{}{}
				defer func() { <-turn }()
				for _, fault := range faultsIn(t, gcc, own, file) {
					t.Errorf("%s: %s", file, fault)
				}
			}()
		}
	}
	all.Wait()
	t.Logf("%d C files analyzed", analyzed)
}

// onTheLayer lists the C files of a package that include own.h.
func onTheLayer(t *testing.T, pkg string) []string {
	t.Helper()
	files, err := filepath.Glob(pkg + "/*.c")
	if err != nil {
		t.Fatal(err)
	}
	var layered []string
	for _, file := range files {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), "\n#include \"own.h\"\n") {
			layered = append(layered, file)
		}
	}
	return layered
}

// cgoFlags returns what a C file of a Go package is compiled with beyond
// PHP's headers: the package's own flags, and the header of the functions
// that Go exports to it (_cgo_export.h), which cgo writes for this test as
// it does for a build.
func cgoFlags(t *testing.T, pkg string) []string {
	t.Helper()
	list := func(field string) []string {
		out, err := exec.Command("go", "list", "-f", "{{join ."+field+" \" \"}}", pkg).Output()
		if err != nil {
			t.Fatalf("go list %s: %v", pkg, err)
		}
		return strings.Fields(string(out))
	}
	_, includes := phpIncludes(t)
	flags := append(list("CgoCFLAGS"), includes...)
	flags = append(flags, strings.Fields(os.Getenv("CGO_CFLAGS"))...)
	dir := t.TempDir()
	args := append([]string{"tool", "cgo", "-objdir", dir, "--"}, flags...)
	cgo := exec.Command("go", append(args, list("CgoFiles")...)...)
	cgo.Dir = pkg
	if out, err := cgo.CombinedOutput(); err != nil {
		t.Fatalf("cgo for %s: %v\n%s", pkg, err, out)
	}
	return append(flags, "-I", dir, "-I", pkg)
}
