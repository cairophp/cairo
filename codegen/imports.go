package codegen

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/bufbuild/protocompile"
)

// Imports resolves a .proto file and its imports inside dirs alone, through
// an os.Root of each: a .proto file may be somebody else's, and its import
// of "../../x" or of a link that leads out must read no other file of the
// machine, whose text a parse error would show. Google's well-known types
// come with protocompile.WithStandardImports around it.
func Imports(dirs []string) protocompile.Resolver {
	return protocompile.ResolverFunc(func(path string) (protocompile.SearchResult, error) {
		var refused error
		for _, dir := range dirs {
			root, err := os.OpenRoot(dir)
			if err != nil {
				continue
			}
			f, err := root.Open(path)
			root.Close() // the file stays open
			if err == nil {
				return protocompile.SearchResult{Source: f}, nil
			}
			if !errors.Is(err, fs.ErrNotExist) && refused == nil {
				refused = fmt.Errorf("%s: not inside %s", path, dir)
			}
		}
		if refused != nil {
			return protocompile.SearchResult{}, refused
		}
		return protocompile.SearchResult{}, fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	})
}
