package grpcserver

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bufbuild/protocompile"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"

	"github.com/cairophp/cairo/codegen"
)

// CompileProtos compiles .proto files (and their imports) into a registry.
func CompileProtos(paths []string) (*protoregistry.Files, error) {
	files := new(protoregistry.Files)
	return files, AddProtos(files, paths)
}

// AddProtos compiles .proto files (and their imports) and adds them to files.
// Each is compiled from its own directory, so two of them may have one name
// there (v1/shop.proto and v2/shop.proto are both shop.proto), and so may
// what they import: a registry tells its files apart by their names, and the
// one that comes later is registered with as much of its directory in front
// as makes its name its own.
func AddProtos(files *protoregistry.Files, paths []string) error {
	for _, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return err
		}
		dir := filepath.Dir(abs)
		c := protocompile.Compiler{Resolver: protocompile.WithStandardImports(codegen.Imports([]string{dir}))}
		compiled, err := c.Compile(context.Background(), filepath.Base(abs))
		if err != nil {
			return fmt.Errorf("compile %s: %w", p, err)
		}
		set := protoSet{files: files, dir: dir, added: map[string]string{}}
		for _, f := range compiled {
			if _, err := set.add(f); err != nil {
				return fmt.Errorf("register %s: %w", p, err)
			}
		}
	}
	return nil
}

// protoSet is one .proto file with its imports, on its way into files.
type protoSet struct {
	files *protoregistry.Files
	dir   string            // where the names of its files begin
	added map[string]string // the name of each file that was added -> its name in files
}

// add registers f, its imports first, and returns its name in the registry.
func (s *protoSet) add(f protoreflect.FileDescriptor) (string, error) {
	if name, ok := s.added[f.Path()]; ok {
		return name, nil
	}
	p := protodesc.ToFileDescriptorProto(f)
	imports := f.Imports()
	for i := range imports.Len() {
		name, err := s.add(imports.Get(i).FileDescriptor)
		if err != nil {
			return "", err
		}
		p.Dependency[i] = name
	}
	name, err := s.register(p, f)
	s.added[f.Path()] = name
	return name, err
}

func (s *protoSet) register(p *descriptorpb.FileDescriptorProto, f protoreflect.FileDescriptor) (string, error) {
	if had := s.has(p, f); had != nil {
		return had.Path(), nil
	}
	p.Name = proto.String(s.freeName(f.Path()))
	// The compiler's descriptors answer each question (a field's kind, a
	// file's syntax) through a wrapper, which dynamicpb and protojson ask
	// for every field of every message; protobuf-go's own are built once.
	native, err := protodesc.NewFile(p, s.files)
	if err != nil {
		return "", err
	}
	return native.Path(), s.files.RegisterFile(native)
}

// has returns the registered file that p is, whatever name it has there: the
// same file may be declared itself and be another one's import. Protobuf's
// own files are the ones that came first, also when an app has a copy of
// another version. A file that defines a type of another one in another way
// is not found, and the registry refuses it with the type's name.
func (s *protoSet) has(p *descriptorpb.FileDescriptorProto, f protoreflect.FileDescriptor) protoreflect.FileDescriptor {
	had, err := s.files.FindFileByPath(f.Path())
	if name := firstType(f); name != "" {
		var d protoreflect.Descriptor
		if d, err = s.files.FindDescriptorByName(name); err == nil {
			had = d.ParentFile()
		}
	}
	if err != nil {
		return nil
	}
	if strings.HasPrefix(f.Path(), "google/protobuf/") || bytes.Equal(definition(protodesc.ToFileDescriptorProto(had)), definition(p)) {
		return had
	}
	return nil
}

func firstType(f protoreflect.FileDescriptor) protoreflect.FullName {
	switch {
	case f.Messages().Len() > 0:
		return f.Messages().Get(0).FullName()
	case f.Enums().Len() > 0:
		return f.Enums().Get(0).FullName()
	case f.Services().Len() > 0:
		return f.Services().Get(0).FullName()
	case f.Extensions().Len() > 0:
		return f.Extensions().Get(0).FullName()
	}
	return ""
}

// definition is what a file defines, without its name and what its options
// say to code generators (go_package).
func definition(p *descriptorpb.FileDescriptorProto) []byte {
	p = proto.CloneOf(p)
	p.Name, p.SourceCodeInfo = nil, nil
	if p.Options != nil {
		p.Options = &descriptorpb.FileOptions{Features: p.Options.Features}
	}
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(p)
	if err != nil {
		return nil // never: the file was just made from its descriptor
	}
	return b
}

// freeName is name, with as many directories in front as no file in the
// registry has.
func (s *protoSet) freeName(name string) string {
	parts := strings.Split(filepath.ToSlash(filepath.Join(s.dir, filepath.FromSlash(name))), "/")
	for n := strings.Count(name, "/") + 2; n < len(parts); n++ {
		if _, err := s.files.FindFileByPath(name); err != nil {
			break
		}
		name = strings.Join(parts[len(parts)-n:], "/")
	}
	return name
}
