package grpcserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

func describe(tb testing.TB, path string, name protoreflect.FullName) protoreflect.MessageDescriptor {
	tb.Helper()
	files, err := CompileProtos([]string{path})
	if err != nil {
		tb.Fatal(err)
	}
	d, err := files.FindDescriptorByName(name)
	if err != nil {
		tb.Fatal(err)
	}
	return d.(protoreflect.MessageDescriptor)
}

// A file that imports a well-known type compiles, and its messages still
// read and write that type as protojson does.
func TestCompileProtosWithImports(t *testing.T) {
	desc := describe(t, "../../codegen/testdata/shop.proto", "shop.v1.Order")
	in := dynamicpb.NewMessage(desc)
	const text = `{"id":"7", "createdAt":"2026-11-22T10:00:00Z"}`
	if err := protojson.Unmarshal([]byte(text), in); err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	out := dynamicpb.NewMessage(desc)
	if err := proto.Unmarshal(raw, out); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(in, out) {
		t.Errorf("round trip changed the message: %v, want %v", out, in)
	}
}

// protoTree writes .proto files, by their paths, into a new directory and
// returns it.
func protoTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("syntax = \"proto3\";\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Each file is compiled from its own directory, so files of two directories
// may have one name, and so may what they import. A file that is reached in
// two ways, or that two directories have a copy of, is one.
func TestCompileProtosOfOneName(t *testing.T) {
	dir := protoTree(t, map[string]string{
		"a/v1/shop.proto":  "package a.v1; import \"types.proto\"; message Item { a.v1.Id id = 1; common.Money price = 2; } import \"money.proto\";",
		"a/v1/types.proto": "package a.v1; message Id { string v = 1; }",
		"a/v1/money.proto": "package common; option go_package = \"a\"; message Money { int64 cents = 1; }",
		"b/v1/shop.proto":  "package b.v1; import \"types.proto\"; message Item { b.v1.Id id = 1; common.Money price = 2; } import \"money.proto\";",
		"b/v1/types.proto": "package b.v1; message Id { int64 v = 1; }",
		"b/v1/money.proto": "package common; option go_package = \"b\"; message Money { int64 cents = 1; }",
		"b/all.proto":      "package b; import \"v1/types.proto\"; message All { repeated b.v1.Id ids = 1; }",
	})
	var paths []string
	for _, p := range []string{"a/v1/shop.proto", "b/v1/shop.proto", "b/all.proto", "b/v1/types.proto", "a/v1/shop.proto"} {
		paths = append(paths, filepath.Join(dir, p))
	}
	files, err := CompileProtos(paths)
	if err != nil {
		t.Fatal(err)
	}
	if files.NumFiles() != 6 {
		t.Errorf("%d files are registered, want 6: shop and types of each, all, and one money", files.NumFiles())
	}
	for name, text := range map[protoreflect.FullName]string{
		"a.v1.Item": `{"id":{"v":"x"}, "price":{"cents":"5"}}`,
		"b.v1.Item": `{"id":{"v":"7"}, "price":{"cents":"5"}}`,
		"b.All":     `{"ids":[{"v":"7"}]}`,
	} {
		d, err := files.FindDescriptorByName(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := protojson.Unmarshal([]byte(text), dynamicpb.NewMessage(d.(protoreflect.MessageDescriptor))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// One type that two files define in two ways is an error with the type's
// name: whose definition counted would be a matter of their order.
func TestCompileProtosRefusesTwoDefinitions(t *testing.T) {
	dir := protoTree(t, map[string]string{
		"a/shop.proto": "package shop; message Item { string sku = 1; }",
		"b/shop.proto": "package shop; message Item { string sku = 1; int64 qty = 2; }",
		"c/more.proto": "package shop; message Other {} message Item {}",
	})
	for _, second := range []string{"b/shop.proto", "c/more.proto"} {
		_, err := CompileProtos([]string{filepath.Join(dir, "a/shop.proto"), filepath.Join(dir, second)})
		if err == nil || !strings.Contains(err.Error(), "shop.Item") || !strings.Contains(err.Error(), second) {
			t.Errorf("%s: %v, want an error with the file and shop.Item", second, err)
		}
	}
}

// An app may have a copy of protobuf's own files among its .proto files, of
// another version than the ones that Cairo has.
func TestCompileProtosWithACopyOfProtobufsFiles(t *testing.T) {
	dir := protoTree(t, map[string]string{
		"a/one.proto":                       "package one; import \"google/protobuf/timestamp.proto\"; message One { google.protobuf.Timestamp at = 1; }",
		"b/two.proto":                       "package two; import \"google/protobuf/timestamp.proto\"; message Two { google.protobuf.Timestamp at = 1; }",
		"b/google/protobuf/timestamp.proto": "package google.protobuf; option java_package = \"x\"; message Timestamp { int64 seconds = 1; int32 nanos = 2; reserved 3; }",
	})
	for _, paths := range [][]string{{"a/one.proto", "b/two.proto"}, {"b/two.proto", "a/one.proto"}} {
		files, err := CompileProtos([]string{filepath.Join(dir, paths[0]), filepath.Join(dir, paths[1])})
		if err != nil {
			t.Fatalf("%v: %v", paths, err)
		}
		for _, name := range []protoreflect.FullName{"one.One", "two.Two"} {
			d, err := files.FindDescriptorByName(name)
			if err != nil {
				t.Fatal(err)
			}
			if err := protojson.Unmarshal([]byte(`{"at":"2026-12-28T10:00:00Z"}`), dynamicpb.NewMessage(d.(protoreflect.MessageDescriptor))); err != nil {
				t.Errorf("%v: %s: %v", paths, name, err)
			}
		}
	}
}
