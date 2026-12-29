package codegen

import (
	"bytes"
	"encoding/base64"
	"fmt"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// serviceProtoFile is what the generated code of a service knows of its .proto
// file, as protoc's Go code has it: the server and the client need no .proto
// file at run time, and both have the one that the classes were made from.
// It is a class of its own, which the interface names in its attribute: PHP
// refuses a class whose two interfaces have a constant of one name.
func serviceProtoFile(ns string, s protoreflect.ServiceDescriptor) File {
	cls := serviceClass(s, "Proto")
	var b bytes.Buffer
	header(&b, ns, s.ParentFile().Path())
	fmt.Fprintf(&b, "/** What %s and %s know of the .proto file. */\nfinal class %s\n{\n",
		serviceClass(s, "Interface"), serviceClass(s, "Client"), cls)
	b.WriteString("    /** The .proto file and its imports, as a base64 FileDescriptorSet. */\n    public const DESCRIPTORS = ")
	enc := descriptorSet(s.ParentFile())
	for i := 0; i < len(enc); i += 96 {
		if i > 0 {
			b.WriteString("\n        . ")
		}
		fmt.Fprintf(&b, "'%s'", enc[i:min(i+96, len(enc))])
	}
	b.WriteString(";\n\n    /** The message classes of the streaming methods: [request, reply]. */\n    public const STREAMING = [\n")
	ms := s.Methods()
	for i := range ms.Len() {
		if m := ms.Get(i); m.IsStreamingClient() || m.IsStreamingServer() {
			fmt.Fprintf(&b, "        '%s' => [%s, %s],\n", m.Name(), classConst(m.Input()), classConst(m.Output()))
		}
	}
	b.WriteString("    ];\n}\n")
	return File{Path: filePath(ns, cls), Content: b.String()}
}

// descriptorSet is fd and everything it imports, as a base64
// FileDescriptorSet, dependencies first.
func descriptorSet(fd protoreflect.FileDescriptor) string {
	set := &descriptorpb.FileDescriptorSet{}
	seen := map[string]bool{}
	var add func(protoreflect.FileDescriptor)
	add = func(f protoreflect.FileDescriptor) {
		if seen[f.Path()] {
			return
		}
		seen[f.Path()] = true
		imports := f.Imports()
		for i := 0; i < imports.Len(); i++ {
			add(imports.Get(i).FileDescriptor)
		}
		fp := protodesc.ToFileDescriptorProto(f)
		fp.SourceCodeInfo = nil
		set.File = append(set.File, fp)
	}
	add(fd)
	raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(set)
	if err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(raw)
}
