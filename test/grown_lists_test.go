package test

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A list that grows notes its new room once it has the memory, not before.
// An allocation of PHP's can end in a fatal error (the hard memory limit),
// which jumps out of the function, and code still runs on the thread
// afterwards (a shutdown function, a stream's close): a list whose room was
// noted first would say that it has room it never got. So what an allocation
// is asked for is a local of its function until the call has returned. This
// reads Cairo's C a line at a time and fails where the size of an allocation
// names a variable that outlives the call, or a field, which the function
// wrote before it.
func TestAListNotesItsRoomAfterItsMemory(t *testing.T) {
	for _, c := range notedEarlyCases {
		if got := strings.Join(notedEarly(cLinesOf(c.code)), "; "); got != c.found {
			t.Errorf("%s: found %q, want %q", c.name, got, c.found)
		}
	}
	allocations := 0
	for _, pattern := range []string{"../internal/core/*.[ch]", "../internal/sapi/*.[ch]"} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			source, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			lines := cLinesOf(string(source))
			for _, early := range notedEarly(lines) {
				t.Errorf("%s:%s is written before the allocation that is asked for that much, and a fatal error in the call leaves it saying more than there is: ask for a local, and write it once the call is back", file, early)
			}
			allocations += len(allocsOf(lines))
		}
	}
	if allocations == 0 {
		t.Fatal("found no allocation in Cairo's C: the test looks at nothing")
	}
}

// What the test must find, for its silence to mean something, and what it
// must leave alone: the line of each allocation and what its size names.
var notedEarlyCases = []struct{ name, code, found string }{
	{"the room of a list of the thread", `
static void push(void *one)
{
	if (n == cap) {
		cap = cap == 0 ? 16 : cap * 2;
		list = safe_erealloc(list, cap, sizeof(*list), 0);
	}
	list[n++] = one;
}`, "6: cap"},
	{"a field", `
static void push(list *l, void *one)
{
	if (l->n == l->cap) {
		l->cap *= 2;
		l->items = erealloc(l->items, l->cap * sizeof(*l->items));
	}
}`, "6: l->cap"},
	{"a static of the function", `
static char *buffer(void)
{
	static __thread size_t room;
	room += 64;
	return emalloc(room);
}`, "6: room"},
	{"written in the call", `
static void grow(void)
{
	list = realloc(list, (cap *= 2) * sizeof(*list));
}`, "4: cap"},
	{"a call that goes on to the next line", `
static void grow(void)
{
	cap *= 2;
	list = safe_erealloc(list,
		cap, sizeof(*list), 0);
}`, "5: cap"},
	{"a local, noted once the call is back", `
static void push(void *one)
{
	if (n == cap) {
		uint32_t room = cap == 0 ? 16 : cap * 2;
		list = safe_erealloc(list, room, sizeof(*list), 0);
		cap = room;
	}
	list[n++] = one;
}`, ""},
	{"the second local of a declaration", `
static char *both(const char *a)
{
	size_t n = strlen(a), m = sizeof(b);
	m += 1;
	return malloc(n + m);
}`, ""},
	{"a parameter", `
static void *least(void *memory, size_t least)
{
	least += 8;
	return realloc(memory, least);
}`, ""},
	{"a count that is raised afterwards", `
static void add(void)
{
	slots = safe_erealloc(slots, count + 1, sizeof(*slots), 0);
	count++;
}`, ""},
}

var (
	allocCall   = regexp.MustCompile(`\b(?:unsafe_)?(?:safe_)?p?e?(m|c|re)alloc\w*\(`)
	sizeofCall  = regexp.MustCompile(`sizeof\s*\([^()]*(?:\([^()]*\))?[^()]*\)`)
	inParens    = regexp.MustCompile(`\([^()]*\)`)
	cPlace      = regexp.MustCompile(`[A-Za-z_]\w*(?:(?:->|\.)\w+)*`)
	staticLocal = regexp.MustCompile(`^\s+static\b`)
	declaration = regexp.MustCompile(`^\s*(?:(?:const|unsigned|signed|struct|enum|volatile)\s+)*(\w+)\s+\**\w+\s*[=,;\[]`)
	noType      = map[string]bool{"return": true, "else": true, "goto": true, "case": true, "sizeof": true}
)

// cLinesOf is a C file's lines without their // comments.
func cLinesOf(source string) []string {
	lines := strings.Split(source, "\n")
	for i, line := range lines {
		if k := strings.Index(line, "//"); k >= 0 {
			lines[i] = line[:k]
		}
	}
	return lines
}

// allocsOf lists the lines that allocate.
func allocsOf(lines []string) []int {
	var at []int
	for i, line := range lines {
		if allocCall.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			at = append(at, i)
		}
	}
	return at
}

// notedEarly lists each line whose allocation is asked for something that
// its function wrote before the call, with what that names that is no local
// of the function: "6: cap".
func notedEarly(lines []string) []string {
	var early []string
	for _, at := range allocsOf(lines) {
		top := at // the brace that the function's body begins with
		for top > 0 && !strings.HasPrefix(lines[top], "{") {
			top--
		}
		head := top // the lines above it that declare the function: its parameters
		for head > 0 && strings.TrimSpace(lines[head-1]) != "" && !strings.HasSuffix(strings.TrimSpace(lines[head-1]), ";") {
			head--
		}
		call := lines[at] // with the lines that it goes on to
		for next := at + 1; next < len(lines) && strings.Count(call, "(") > strings.Count(call, ")"); next++ {
			call += " " + strings.TrimSpace(lines[next])
		}
		before := append(append([]string{}, lines[top:at]...), call)
		var names []string
		for _, place := range cPlace.FindAllString(sizesOf(call), -1) {
			if isWritten(place, before) && !isLocal(place, lines[head:at+1]) {
				names = append(names, place)
			}
		}
		if names != nil {
			early = append(early, fmt.Sprintf("%d: %s", at+1, strings.Join(names, ", ")))
		}
	}
	return early
}

// sizesOf is what the allocations of a statement are asked for: their
// arguments, without what stands inside a sizeof and, for a realloc, without
// the memory it is given.
func sizesOf(statement string) string {
	var sizes strings.Builder
	for _, call := range allocCall.FindAllStringSubmatchIndex(statement, -1) {
		args, first := argsOf(statement[call[1]:])
		if statement[call[2]:call[3]] == "re" {
			args = args[first:]
		}
		sizes.WriteString(sizeofCall.ReplaceAllString(args, "") + " ")
	}
	return sizes.String()
}

// argsOf is the arguments of a call, from behind its opening parenthesis to
// the one that closes it, and where the first of them ends.
func argsOf(rest string) (string, int) {
	depth, first := 1, -1
	for k := 0; k < len(rest); k++ {
		switch {
		case rest[k] == '(':
			depth++
		case rest[k] == ')':
			depth--
		case rest[k] == ',' && depth == 1 && first < 0:
			first = k
		}
		if depth == 0 {
			rest = rest[:k]
		}
	}
	if first < 0 {
		first = len(rest)
	}
	return rest, first
}

// isWritten tells whether one of the lines assigns to the place or counts it.
func isWritten(place string, lines []string) bool {
	name := regexp.QuoteMeta(place)
	writes := regexp.MustCompile(`(?:^|[^\w>.])` + name + `\s*(?:(?:[-+*/%|&^]|<<|>>)?=(?:[^=]|$)|\+\+|--)|(?:\+\+|--)\s*` + name + `\b`)
	for _, line := range lines {
		if writes.MatchString(line) {
			return true
		}
	}
	return false
}

// isLocal tells whether the function declares the place, as a parameter or
// as a variable that is gone with the call that a fatal error leaves: a
// field is never one, and neither is a static of the function.
func isLocal(place string, function []string) bool {
	if strings.ContainsAny(place, ".>") {
		return false
	}
	name := regexp.QuoteMeta(place)
	first := regexp.MustCompile(`(\w+)\s+\**` + name + `\s*(?:=|;|,|\)|\[)`) // `size_t n`, in a declaration or among the parameters
	later := regexp.MustCompile(`,\s*\**` + name + `\s*(?:=|;|,|\[)`)        // `, m` of `size_t n = 1, m = 2;`
	for _, line := range function {
		if staticLocal.MatchString(line) {
			continue
		}
		for _, found := range first.FindAllStringSubmatch(line, -1) {
			if !noType[found[1]] {
				return true
			}
		}
		if begins := declaration.FindStringSubmatch(line); begins != nil && !noType[begins[1]] && later.MatchString(flat(line)) {
			return true
		}
	}
	return false
}

// flat is a line without what stands in parentheses: the commas that are
// left part the variables of a declaration.
func flat(line string) string {
	for inParens.MatchString(line) {
		line = inParens.ReplaceAllString(line, "")
	}
	return line
}
