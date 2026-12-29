package core

/*
#include <stdlib.h>
*/
import "C"

import "github.com/cairophp/cairo/internal/wire"

// goCairoInfo is what cairo_info() answers thread tid, in internal/wire's
// form: its *n bytes, which the caller frees.
//
//export goCairoInfo
func goCairoInfo(tid C.int, n *C.int) *C.char {
	b := threadInfo(int(tid))
	*n = C.int(len(b))
	return (*C.char)(C.CBytes(b))
}

// threadInfo is what a PHP thread asks as it starts: which it is, and what
// Cairo's PHP loads there.
func threadInfo(tid int) []byte {
	e := engine
	mode := "declare"
	t := e.own(C.int(tid))
	if e.cli {
		mode = "cli"
		t = nil
	} else if t != nil {
		if t.info != nil {
			return t.info
		}
		mode = "serve"
		if t.pool == poolOffload {
			mode = "offload"
		}
	}
	info := map[string]any{
		"mode": mode, "server": e.serverFile, "thread": tid, "script": e.script, "php": phpAtStart, "classes": phpOnUse,
		"program":  e.program,
		"threads":  e.threads,
		"reloaded": e.reloads.Load() > 0,
		"late":     mode == "offload" && e.lateOffload,
	}
	if e.config != nil && mode != "cli" {
		info["config"] = e.config
	}
	if e.entry != "" && (mode == "declare" || e.spec.Entry) {
		info["entry"], info["args"] = e.entry, e.entryArgs
	}
	b := wire.Encode(info)
	if t != nil {
		t.info = b
	}
	return b
}
