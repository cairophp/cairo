package config

import (
	"errors"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Hooks are the runtime hooks: which of PHP's waits suspend only their fiber.
// All are on; the file turns one off by its name, or every one with false.
type Hooks struct {
	Sleep      *bool `yaml:"sleep"`
	Sockets    *bool `yaml:"sockets"`
	Connect    *bool `yaml:"connect"`
	DNS        *bool `yaml:"dns"`
	Curl       *bool `yaml:"curl"`
	Pgsql      *bool `yaml:"pgsql"`
	Extensions *bool `yaml:"extensions"` // of the extensions on Cairo's list and non_blocking's
	Loaded     *bool `yaml:"loaded"`     // with extensions: the loaded ones that are known to hold the thread
}

func (h *Hooks) decodeShort(n *yaml.Node) error {
	switch n.Value {
	case "true":
		*h = Hooks{}
	case "false":
		off := false
		*h = Hooks{&off, &off, &off, &off, &off, &off, &off, &off}
	default:
		return errors.New("want false for none, or a hook's name with true or false per line")
	}
	return nil
}

// flags is what App::hooks() takes: the constants of Cairo\Hook
// (php/hooks.php; TestHookFlagsArePHPs compares them).
func (h *Hooks) flags() int {
	flags := 0
	for _, hook := range []struct {
		on   *bool
		flag int
	}{
		{h.Sleep, 1}, {h.Sockets, 2}, {h.Connect, 4}, {h.DNS, 8},
		{h.Curl, 16}, {h.Pgsql, 32}, {h.Extensions, 64}, {h.Loaded, 128},
	} {
		if hook.on == nil || *hook.on {
			flags |= hook.flag
		}
	}
	return flags
}

// NonBlocking is an extension whose waits suspend only their fiber, in what
// App::nonBlocking() takes: a name alone, or the name and its level.
type NonBlocking struct {
	Name          string `yaml:"name"`           // "memcached", "sockets:socket_read", "pdo:sqlite"
	Concurrent    bool   `yaml:"concurrent"`     // fibers inside it at the same time, each on its own connection
	Max           *int   `yaml:"max"`            // with concurrent: at most so many
	PerConnection bool   `yaml:"per_connection"` // turns on each connection
}

func (e *NonBlocking) decodeShort(n *yaml.Node) error {
	*e = NonBlocking{Name: n.Value}
	return nil
}

// extensionRE is an entry of the lists, as App::entry() has it: an
// extension, one of its functions or methods, or a PDO driver.
var extensionRE = regexp.MustCompile(`^[A-Za-z0-9_]{1,63}(:[A-Za-z0-9_\\]{1,60}(::[A-Za-z0-9_]{1,30})?)?$`)

const wantExtension = "want an extension's name, one of its functions (\"sockets:socket_read\") or a PDO driver (\"pdo:sqlite\"), got %q"

func (f *File) checkExtensions() error {
	listed := map[string]bool{} // PHP tells no case of a name
	for i, e := range f.NonBlocking {
		at := "non_blocking[" + strconv.Itoa(i) + "]"
		switch {
		case !extensionRE.MatchString(e.Name):
			return f.at(at, wantExtension, e.Name)
		case listed[strings.ToLower(e.Name)]:
			return f.at(at, "%s is listed twice", e.Name)
		case e.PerConnection && e.Concurrent:
			return f.at(at, "per_connection and concurrent are two levels, name one")
		case e.Max != nil && !e.Concurrent:
			return f.at(at+".max", "goes with concurrent: true")
		case e.Max != nil && (*e.Max < 1 || *e.Max > 64):
			return f.at(at+".max", "want 1 to 64")
		}
		listed[strings.ToLower(e.Name)] = true
	}
	for i, name := range f.Blocking {
		at := "blocking[" + strconv.Itoa(i) + "]"
		if !extensionRE.MatchString(name) {
			return f.at(at, wantExtension, name)
		}
		if listed[strings.ToLower(name)] {
			return f.at(at, "%s is in non_blocking too", name)
		}
	}
	return nil
}

// extensionCalls are the setters of the hooks and the two lists.
func (f *File) extensionCalls() [][]any {
	calls := [][]any{}
	if f.Hooks != nil {
		calls = append(calls, f.call("hooks", "hooks", f.Hooks.flags()))
	}
	for i, e := range f.NonBlocking {
		most := 0
		if e.Max != nil {
			most = *e.Max
		}
		calls = append(calls, f.call("non_blocking["+strconv.Itoa(i)+"]", "nonBlocking", []string{e.Name}, e.Concurrent, most, e.PerConnection))
	}
	if len(f.Blocking) > 0 {
		calls = append(calls, f.call("blocking", "blocking", f.Blocking))
	}
	return calls
}
