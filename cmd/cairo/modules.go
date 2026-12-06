package main

import (
	"fmt"
	"runtime/debug"
)

// modules are the Go modules that a custom build added to the binary, by
// their paths: scripts/go-modules writes the file that sets it.
var modules []string

// printVersion is `cairo version`: the version and, for a custom build, a
// line for each module that was added, with the version and the checksum Go
// recorded when it built the binary, so that what runs can be audited.
func printVersion() {
	fmt.Println("cairo", version)
	info, _ := debug.ReadBuildInfo()
	for _, path := range modules {
		fmt.Println(" ", moduleLine(path, info))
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
