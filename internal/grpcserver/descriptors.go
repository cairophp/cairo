package grpcserver

import (
	"encoding/base64"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// Descriptors reads the compiled .proto file, with its imports, that
// `cairo gen` writes into PHP: a base64 FileDescriptorSet.
func Descriptors(text string) (*protoregistry.Files, error) {
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("descriptors: %w", err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &set); err != nil {
		return nil, fmt.Errorf("descriptors: %w", err)
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		return nil, fmt.Errorf("descriptors: %w", err)
	}
	return files, nil
}

// addDescriptors adds the file that defines a service, with its imports, to
// files. `cairo gen` names a file by its base name, so two services may have
// two files of one name: the later one gets the service's name in front.
func addDescriptors(files *protoregistry.Files, sv Service) error {
	compiled, err := Descriptors(sv.Descriptors)
	if err != nil {
		return err
	}
	d, err := compiled.FindDescriptorByName(protoreflect.FullName(sv.Name))
	if err != nil {
		return fmt.Errorf("the generated code does not define it: %w", err)
	}
	set := protoSet{files: files, dir: "/" + strings.ReplaceAll(sv.Name, ".", "/"), added: map[string]string{}}
	if _, err := set.add(d.ParentFile()); err != nil {
		return fmt.Errorf("%w (two .proto files, or two versions of one, define it differently: run `cairo gen` again for all of them)", err)
	}
	return nil
}
