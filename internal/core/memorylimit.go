package core

/*
#include "total_memory.h"
*/
import "C"

import (
	"bufio"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/cairophp/cairo/internal/spec"
)

// limitTotalMemory tells the PHP threads from which total on requests wait
// for memory (total_memory.c): what the app named, or three quarters of what
// the process may have. The rest is for what is not PHP's: Go, opcache, the
// code, the bodies on their way.
func limitTotalMemory(s *spec.Spec) {
	limit := availableMemory() / 4 * 3
	if s.MaxTotalMemory != nil {
		limit = *s.MaxTotalMemory
	}
	C.cairo_total_memory_limit(C.int64_t(limit))
}

//export goMemoryFull
func goMemoryFull(have, limit C.int64_t) {
	engine.log.Warn("requests wait for memory: the PHP threads have as much as they may",
		"php_memory_mb", int64(have)>>20, "limit_mb", int64(limit)>>20, "setting", "max_total_memory")
}

// availableMemory is how many bytes the process may have: the lowest limit
// of its control groups, or the machine's memory. 0 when nothing tells.
func availableMemory() int64 {
	return availableIn("/")
}

func availableIn(root string) int64 {
	least := int64(math.MaxInt64)
	lower := func(n int64) {
		if n > 0 && n < least {
			least = n
		}
	}
	lower(machineMemory(filepath.Join(root, "proc/meminfo")))
	for _, group := range controlGroups(filepath.Join(root, "proc/self/cgroup")) {
		mount, file := "sys/fs/cgroup", "memory.max"
		if group.v1 {
			mount, file = "sys/fs/cgroup/memory", "memory.limit_in_bytes"
		}
		// Any group above it can have a lower limit. In a container the path
		// can be the host's, which is not there: the mount is its own group.
		for path := filepath.Clean("/" + group.path); ; path = filepath.Dir(path) {
			lower(numberIn(filepath.Join(root, mount, path, file)))
			if path == "/" {
				break
			}
		}
	}
	if least == math.MaxInt64 {
		return 0
	}
	return least
}

type controlGroup struct {
	v1   bool
	path string
}

// controlGroups is the memory groups that a /proc/PID/cgroup names: the one
// of version 2 ("0::/path") and version 1's ("4:memory:/path").
func controlGroups(file string) []controlGroup {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var groups []controlGroup
	for line := range strings.Lines(string(b)) {
		part := strings.SplitN(strings.TrimSuffix(line, "\n"), ":", 3)
		switch {
		case len(part) != 3:
		case part[0] == "0" && part[1] == "":
			groups = append(groups, controlGroup{path: part[2]})
		case strings.Contains(","+part[1]+",", ",memory,"):
			groups = append(groups, controlGroup{v1: true, path: part[2]})
		}
	}
	return groups
}

// numberIn is the number that a file has, 0 for none ("max").
func numberIn(file string) int64 {
	b, err := os.ReadFile(file)
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// machineMemory is MemTotal of a /proc/meminfo, in bytes.
func machineMemory(file string) int64 {
	f, err := os.Open(file)
	if err != nil {
		return 0
	}
	defer f.Close()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		if kb, ok := strings.CutPrefix(lines.Text(), "MemTotal:"); ok {
			n, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimSuffix(kb, "kB")), 10, 64)
			return n << 10
		}
	}
	return 0
}
