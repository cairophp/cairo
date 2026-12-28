package codegen

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// class is one generated class, and what of the .proto file it is for.
type class struct {
	File
	of protoreflect.Descriptor
}

// classes are those of one run, by their paths in small letters: PHP does
// not tell the case of a class's name, and not every file system does.
type classes map[string]class

// add refuses a class that is another one's to PHP. The same class again,
// of a .proto file that was given twice, is one.
func (cs classes) add(c class) error {
	key := strings.ToLower(c.Path)
	had, twice := cs[key]
	if twice && had.File != c.File {
		return fmt.Errorf("%s of %s and %s of %s would be one PHP class (%s), whose name has no case: rename one of them",
			had.of.FullName(), had.of.ParentFile().Path(), c.of.FullName(), c.of.ParentFile().Path(), c.Path)
	}
	cs[key] = c
	return nil
}

// serviceClass is the class for one side of a service. A message or an enum
// of the file may have that name (OrderClient beside the service Order), and
// it keeps it: other files name the types, and only the app names these two.
func serviceClass(s protoreflect.ServiceDescriptor, side string) string {
	name := safeName(string(s.Name())) + side
	messages, enums := s.ParentFile().Messages(), s.ParentFile().Enums()
	for i := range messages.Len() {
		if strings.EqualFold(className(messages.Get(i)), name) {
			return "PB" + name
		}
	}
	for i := range enums.Len() {
		if strings.EqualFold(className(enums.Get(i)), name) {
			return "PB" + name
		}
	}
	return name
}

// checkMethods refuses a service two of whose methods PHP takes for one: it
// does not tell the case of a method's name either.
func checkMethods(ss protoreflect.ServiceDescriptors) error {
	for i := range ss.Len() {
		seen := map[string]string{"__construct": "the client's constructor"}
		ms := ss.Get(i).Methods()
		for j := range ms.Len() {
			name := string(ms.Get(j).Name())
			key := strings.ToLower(name)
			if other, twice := seen[key]; twice {
				return fmt.Errorf("%s: the method %s would be one PHP method with %s: rename one of them", ss.Get(i).FullName(), name, other)
			}
			seen[key] = name
		}
	}
	return nil
}
