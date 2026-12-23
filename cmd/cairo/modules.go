package main

import (
	"fmt"
	"runtime/debug"
	"strings"
)

// modules are the Go modules that a custom build added to the binary, by
// their paths: scripts/go-modules writes the file that sets it.
var modules []string

// extensions are the PHP extensions that a custom build compiled in, as
// scripts/cairo-ext writes them for the linker (-X main.extensions): an
// entry for each, separated by commas, its fields by |, the name first.
var extensions string

// phpProfile names the profile that the binary's PHP was compiled with
// (scripts/build-static.sh, -X main.phpProfile): for a release, the image
// that scripts/pgo-profiles pins for it. Empty where PHP had none.
var phpProfile string

// printVersion is `cairo version`: the version, the profile its PHP was
// compiled with where it had one and, for a custom build, a line for each
// module that was added, with the version and the checksum Go recorded when
// it built the binary, and one for each PHP extension, with where its source
// came from and what pinned it, so that what runs can be audited.
func printVersion() {
	fmt.Println("cairo", version)
	if phpProfile != "" {
		fmt.Println("  PHP profile:", phpProfile)
	}
	info, _ := debug.ReadBuildInfo()
	for _, path := range modules {
		fmt.Println(" ", moduleLine(path, info))
	}
	for _, entry := range strings.Split(extensions, ",") {
		if name, rest, ok := strings.Cut(entry, "|"); ok {
			fmt.Printf("  extension %s: %s\n", name, strings.ReplaceAll(rest, "|", " "))
		}
	}
}

// moduleLine is what the binary knows of the module at path.
func moduleLine(path string, info *debug.BuildInfo) string {
	if info != nil {
		for _, dep := range info.Deps {
			switch {
			case dep.Path != path:
			case dep.Replace != nil:
				// A directory has no version and no checksum.
				return path + " => " + dep.Replace.Path
			default:
				return path + " " + dep.Version + " " + dep.Sum
			}
		}
	}
	return path
}
