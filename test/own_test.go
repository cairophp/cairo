package test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Cairo's C frees and counts PHP's values through internal/core/own.h, whose
// owners let go of what they hold at every way out of a function. The
// extension in testdata/own-ext uses each part of it as Cairo's own code
// does, beside the same code written with PHP's calls by hand, and check.php
// requires the same result on every way out, an empty place wherever a value
// moved out or was dropped, and no memory left after 20,000 rounds.
func TestOwnersLetGoOnEveryWayOut(t *testing.T) {
	env := testExtension(t, "own")
	cmd := exec.Command(cairoBin, "php", "testdata/own-ext/check.php")
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "ok ") {
		t.Fatalf("%v\n%s", err, out)
	}
}

// What own.h cannot make safe it makes impossible to write: in a file that
// includes it, PHP's own calls that free, count or copy a value without a
// count do not compile, and neither does a copy of an owner by any spelling,
// which would be freed twice, a place that takes a pointer from a function
// nobody said makes one, a write through a borrowed pointer, an index that
// is known to be past the end, or a return of an owner's inside. Each file
// of testdata/own-ext/refused is one such line, and names in its first line
// what the compiler has to say about it, so a file that fails for another
// reason is no proof. Compiled as a build compiles: what the compiler knows
// of an index it knows once it optimizes.
func TestOwnRefusesAFreeOrACountByHand(t *testing.T) {
	_, includes := phpIncludes(t)
	files, err := filepath.Glob("testdata/own-ext/refused/*.c")
	if err != nil || len(files) == 0 {
		t.Fatalf("no files to refuse: %v", err)
	}
	for _, compiler := range []string{"gcc", "clang"} {
		t.Run(compiler, func(t *testing.T) {
			cc, err := exec.LookPath(compiler)
			if err != nil {
				t.Skipf("no %s", compiler)
			}
			var all sync.WaitGroup
			atOnce := make(chan struct{}, runtime.NumCPU())
			for _, file := range files {
				want := refusal(t, file)
				all.Add(1)
				go func() {
					defer all.Done()
					atOnce <- struct{}{}
					defer func() { <-atOnce }()
					args := append([]string{"-O2", "-c", "-o", os.DevNull, file}, includes...)
					out, err := compilerOutput(cc, args...)
					if err == nil {
						t.Errorf("%s compiles", file)
					} else if !saysOneOf(string(out), want) {
						t.Errorf("%s is refused, but not for %q:\n%s", file, want, out)
					}
				}()
			}
			all.Wait()
		})
	}
}

// compilerOutput runs a compiler whose messages a test reads, and returns
// them as every machine writes them: in a UTF-8 locale GCC quotes a word
// with ‘ and ’ where it writes ' in the C locale, and a locale can have its
// messages translated.
func compilerOutput(cc string, args ...string) ([]byte, error) {
	cmd := exec.Command(cc, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	return cmd.CombinedOutput()
}

// An index into a list or into owned memory is checked as the code runs. In
// a loop whose index counts up to the count itself the compiler sees that
// the check never fails and leaves it out, so the loop is the one that is
// written by hand. That is the compiler's doing and can be lost without a
// word: a list's index was checked as size_t against a count of 32 bits, and
// GCC kept the check in a loop that followed the pushes, two instructions
// for each element. Each file of testdata/own-ext/proved is such a loop and
// defines OWN_PROVES_INDEX, under which a check that stayed in the code is
// an error (refused/prove_an_unknown_index.c is the one that has to stay).
func TestALoopOverTheCountKeepsNoIndexCheck(t *testing.T) {
	_, includes := phpIncludes(t)
	files, err := filepath.Glob("testdata/own-ext/proved/*.c")
	if err != nil || len(files) == 0 {
		t.Fatalf("no loops to prove: %v", err)
	}
	for _, compiler := range []string{"gcc", "clang"} {
		t.Run(compiler, func(t *testing.T) {
			cc, err := exec.LookPath(compiler)
			if err != nil {
				t.Skipf("no %s", compiler)
			}
			for _, file := range files {
				args := append([]string{"-O2", "-c", "-o", os.DevNull, file}, includes...)
				if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
					t.Errorf("%s: %v\n%s", file, err, out)
				}
			}
		})
	}
}

// A push asks whether its list is full and jumps to the path that grows it.
// What that path reads of the index, the compilers keep a copy of before the
// jump of every push: it asked for room for the index and one more, and a
// loop of pushes then ran 17% slower than one by hand with GCC and 8% with
// Clang, with the same number of instructions. So the path grows from the
// room alone, and the loop of testdata/own-ext/proved/after_pushes.c, whose
// first loop is its pushes, begins with the compare. A compiler that writes
// the loop another way fails here too: measure own_t_push against
// own_t_push_hand then, and say here how the loop reads. amd64 only: the
// copy is the index made 64 bits wide, which other machines do otherwise.
func TestAPushKeepsNoCopyOfItsIndex(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("told by amd64's instructions")
	}
	_, includes := phpIncludes(t)
	for _, compiler := range []string{"gcc", "clang"} {
		t.Run(compiler, func(t *testing.T) {
			cc, err := exec.LookPath(compiler)
			if err != nil {
				t.Skipf("no %s", compiler)
			}
			args := append([]string{"-O2", "-S", "-o", "-", "testdata/own-ext/proved/after_pushes.c"}, includes...)
			out, err := exec.Command(cc, args...).Output()
			if err != nil {
				t.Fatal(err)
			}
			first := firstOfFirstLoop(string(out), "f")
			if !strings.HasPrefix(first, "cmp") {
				t.Errorf("the loop of pushes begins with %q, not with the compare of the count and the room", first)
			}
		})
	}
}

// firstOfFirstLoop reads a compiler's assembly from the label of a function
// on, and returns the instruction that the first jump back goes to.
func firstOfFirstLoop(assembly, function string) string {
	_, body, _ := strings.Cut(assembly, "\n"+function+":")
	at := map[string]string{}
	var labels []string
	for _, line := range strings.Split(body, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if label, found := strings.CutSuffix(line, ":"); found {
			labels = append(labels, label)
			continue
		}
		if line == "" || strings.HasPrefix(line, ".") {
			continue
		}
		for _, label := range labels {
			at[label] = line
		}
		labels = labels[:0]
		if word := strings.Fields(line); len(word) == 2 && strings.HasPrefix(word[0], "j") && at[word[1]] != "" {
			return at[word[1]]
		}
	}
	return ""
}

// refusal reads what a file's first line says its compiler error names:
// "// refused: text", or two texts with " | " between them where gcc and
// clang word it differently.
func refusal(t *testing.T, file string) []string {
	t.Helper()
	source, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	first, _, _ := strings.Cut(string(source), "\n")
	want, found := strings.CutPrefix(first, "// refused: ")
	if !found {
		t.Fatalf("%s does not begin with what refuses it", file)
	}
	return strings.Split(want, " | ")
}

func saysOneOf(output string, texts []string) bool {
	for _, text := range texts {
		if strings.Contains(output, text) {
			return true
		}
	}
	return false
}

// Every index into owned memory and every range written to it is checked
// against its count as the code runs, in every build: a reach past the end
// is a fatal error of the PHP request before a byte is touched, and the
// process goes on (its shutdown function runs).
func TestAReachPastOwnedMemoryEndsTheRequest(t *testing.T) {
	env := testExtension(t, "own")
	for _, call := range []string{
		"own_t_memory(4, 'index')", "own_t_memory(4, 'negative')", "own_t_memory(4, 'range')",
		"own_t_list(5, 'index')", "own_t_list(5, 'pop')", "own_t_list(5, 'cut')",
		"own_t_libc(4, 'index')", "own_t_libc(4, 'negative')", "own_t_libc(4, 'range')",
		"own_t_libc(4, 'list')", "own_t_libc(4, 'take')", "own_t_libc(4, 'empty')", "own_t_libc(4, 'first')",
		"own_t_tailed('abcd', 'range')", "own_t_tailed('abcd', 'at')", "own_t_tailed('abcd', 'set')", "own_t_tailed('abcd', 'write')",
		"own_t_buffer('abcd', 16)", "own_t_buffer('abcd', -1)",
		"own_t_text('abcd', 3, 2)", "own_t_text('abcd', 5, 0)", "own_t_text('abcd', 0, -1)",
		"own_t_overwrite('abcd', 3, 'xy')", "own_t_overwrite('abcd', 5, '')", "own_t_overwrite('', 0, 'x')",
		"own_t_call_arg('a', 0)", "own_t_call_arg('a', 3)",
	} {
		code := "register_shutdown_function(function () { echo 'the process goes on'; }); " + call + "; echo 'the call returned';"
		cmd := exec.Command(cairoBin, "php", "-r", code)
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		got := string(out)
		if err == nil || !strings.Contains(got, "cairo: C code reached for element") ||
			!strings.Contains(got, "the process goes on") || strings.Contains(got, "the call returned") {
			t.Errorf("%s: %v\n%s", call, err, got)
		}
	}
}

// val_unshare() is the drop for where nothing may be freed: the last count
// of a value is not let go of that way, which is a fatal error of the PHP
// request before the count is touched.
func TestALastCountIsNotUnshared(t *testing.T) {
	env := testExtension(t, "own")
	code := "register_shutdown_function(function () { echo 'the process goes on'; }); own_t_unshare(0, true); echo 'the call returned';"
	cmd := exec.Command(cairoBin, "php", "-r", code)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	got := string(out)
	if err == nil || !strings.Contains(got, "cairo: C code let go of the last count of a value") ||
		!strings.Contains(got, "the process goes on") || strings.Contains(got, "the call returned") {
		t.Errorf("%v\n%s", err, got)
	}
}

// Memory of libc's is also reached on threads that have no PHP, where no
// request is there to end: the reach is stopped the same way, before a byte
// is touched, and the process ends saying why.
func TestAReachOnAThreadWithNoPHPEndsTheProcess(t *testing.T) {
	env := testExtension(t, "own")
	cmd := exec.Command(cairoBin, "php", "-r", "own_t_off_thread(); echo 'the call returned';")
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	got := string(out)
	if err == nil || !strings.Contains(got, "cairo: C code reached for element 3 of memory that has 1") ||
		strings.Contains(got, "the call returned") {
		t.Errorf("%v\n%s", err, got)
	}
}

// What own.h has no word for is written with PHP's own call under a name
// that begins with unsafe_, as `unsafe` is written in Rust, and so is what
// the compiler has to take a file's word for: that a function of Go's hands
// over memory for its caller to free (MAKES_LIBC and its kin), or that one
// of the file's own returns an object with a count (MAKES_OBJ). The comment
// above each begins "// unsafe:" and says why it is right. The log has their
// number: it is the C that review has to read, and it should not grow.
func TestEveryUnsafeCallSaysWhy(t *testing.T) {
	call := regexp.MustCompile(`\bunsafe_\w+\(|^\s*(MAKES|FILLS)_(STR|LIBC|LIBC_ONE|MEM|OBJ)\(`)
	uses := 0
	for _, pattern := range []string{"../internal/core/*.[ch]", "../internal/sapi/*.[ch]"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasPrefix(filepath.Base(file), "own") {
				continue
			}
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(string(source), "\n")
			for i, line := range lines {
				if !call.MatchString(line) {
					continue
				}
				uses++
				above := i
				for above > 0 && call.MatchString(lines[above-1]) {
					above-- // several under one comment
				}
				if !saysWhy(lines[:above]) {
					t.Errorf("%s:%d: no comment that begins \"// unsafe:\" above %s", file, i+1, strings.TrimSpace(line))
				}
			}
		}
	}
	t.Logf("%d unsafe lines in Cairo's C", uses)
}

// saysWhy tells whether the comment that ends at the last of the lines
// begins with "// unsafe:".
func saysWhy(above []string) bool {
	first := ""
	for i := len(above) - 1; i >= 0; i-- {
		line := strings.TrimSpace(above[i])
		if !strings.HasPrefix(line, "//") {
			break
		}
		first = line
	}
	return strings.HasPrefix(first, "// unsafe:")
}

// byHandHas matches what a C file off the layer must not have: a header of
// PHP's, of an extension or of cgo, the layer's own, and a call of libc's
// allocator.
var byHandHas = regexp.MustCompile(`(?m)^\s*#\s*include\s+[<"](php|zend|Zend/|main/|ext/|SAPI|TSRM|extension\.h|_cgo_export\.h)` +
	`|\b(malloc|calloc|realloc|reallocarray|free|strdup|strndup|asprintf|vasprintf|aligned_alloc|posix_memalign)\s*\(`)

// quotedInclude matches an include of one of Cairo's own headers.
var quotedInclude = regexp.MustCompile(`(?m)^\s*#\s*include\s+"([^"]+)"`)

// offLayerHas is what a C file off the layer must not have and has, in
// itself or in a header of Cairo's that it includes, or "".
func offLayerHas(t *testing.T, file string, seen map[string]bool) string {
	t.Helper()
	if seen[file] {
		return ""
	}
	seen[file] = true
	source, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := withoutComments(string(source))
	if has := byHandHas.FindString(text); has != "" {
		return strings.TrimSpace(has)
	}
	for _, include := range quotedInclude.FindAllStringSubmatch(text, -1) {
		header := filepath.Join(filepath.Dir(file), include[1])
		if _, err := os.Stat(header); err != nil {
			header = filepath.Join("../internal/core", include[1]) // the extensions include the core's headers by name
		}
		if has := offLayerHas(t, header, seen); has != "" {
			return include[1] + ": " + has
		}
	}
	return ""
}

// withoutComments is C source with its line comments taken out.
func withoutComments(source string) string {
	lines := strings.Split(source, "\n")
	for i, line := range lines {
		if at := strings.Index(line, "//"); at >= 0 {
			lines[i] = line[:at]
		}
	}
	return strings.Join(lines, "\n")
}

// New C is on the layer: every C file of the core and of the extensions
// includes own.h, or is one of those named in testdata/own-ext/by_hand.txt:
// C with no PHP in it that allocates nothing, which this test holds each
// of them to. A file that moved to the layer is taken off the list.
func TestNewCIsOnTheLayer(t *testing.T) {
	list, err := os.ReadFile("testdata/own-ext/by_hand.txt")
	if err != nil {
		t.Fatal(err)
	}
	byHand := map[string]bool{}
	for _, line := range strings.Split(string(list), "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			byHand[line] = true
		}
	}
	onLayer := 0
	for _, pattern := range []string{"../internal/core/*.c", "../internal/sapi/*.c"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			name := strings.TrimPrefix(file, "../")
			layered := strings.Contains(string(source), "\n#include \"own.h\"\n")
			switch {
			case layered && byHand[name]:
				t.Errorf("%s is on the layer: take it off testdata/own-ext/by_hand.txt", name)
			case !layered && !byHand[name]:
				t.Errorf("%s does not include own.h as its last include", name)
			case layered:
				onLayer++
			default:
				if has := offLayerHas(t, file, map[string]bool{}); has != "" {
					t.Errorf("%s is not on the layer and has %q: a file with PHP's headers or libc's allocator includes own.h", name, has)
				}
			}
			delete(byHand, name)
		}
	}
	for name := range byHand {
		t.Errorf("testdata/own-ext/by_hand.txt names %s, which is no file", name)
	}
	t.Logf("%d C files on the layer", onLayer)
}
