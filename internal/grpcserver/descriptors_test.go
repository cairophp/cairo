package grpcserver

import (
	"encoding/base64"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// generated is what `cairo gen` has in PHP of the .proto file at path.
func generated(t *testing.T, path string) string {
	t.Helper()
	files, err := CompileProtos([]string{path})
	if err != nil {
		t.Fatal(err)
	}
	set := &descriptorpb.FileDescriptorSet{}
	files.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		set.File = append(set.File, protodesc.ToFileDescriptorProto(f))
		return true
	})
	raw, err := proto.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// The generated code of two services is of one server although their files,
// and what they import, have one name; a type that two of them define
// differently is refused, and so is code that defines another service.
func TestDescriptorsOfServices(t *testing.T) {
	dir := protoTree(t, map[string]string{
		"a/service.proto": "package a; import \"money.proto\"; message M { common.Money m = 1; } service S { rpc Do (M) returns (M); }",
		"a/money.proto":   "package common; message Money { int64 cents = 1; }",
		"b/service.proto": "package b; import \"money.proto\"; message M { common.Money m = 1; } service S { rpc Do (M) returns (M); }",
		"b/money.proto":   "package common; message Money { int64 cents = 1; }",
		"c/service.proto": "package c; import \"money.proto\"; message M { common.Money m = 1; } service S { rpc Do (M) returns (M); }",
		"c/money.proto":   "package common; message Money { string cents = 1; }",
	})
	service := func(name string) Service {
		return Service{Name: name + ".S", Descriptors: generated(t, filepath.Join(dir, name, "service.proto"))}
	}
	files := new(protoregistry.Files)
	for _, name := range []string{"a", "b"} {
		if err := addDescriptors(files, service(name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, name := range []protoreflect.FullName{"a.S", "b.S", "a.M", "b.M", "common.Money"} {
		if _, err := files.FindDescriptorByName(name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := addDescriptors(files, service("c")); err == nil || !strings.Contains(err.Error(), "run `cairo gen` again") {
		t.Errorf("another definition of common.Money: %v", err)
	}
	other := service("a")
	other.Name = "a.T"
	if err := addDescriptors(new(protoregistry.Files), other); err == nil {
		t.Error("a service that its generated code does not define was taken")
	}
	for _, text := range []string{"%", base64.StdEncoding.EncodeToString([]byte("no descriptors"))} {
		if _, err := Descriptors(text); err == nil {
			t.Errorf("Descriptors(%q) was read", text)
		}
	}
}
