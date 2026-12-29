package codegen

import (
	"bytes"
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// enumFile is the class of constants for an enum. Several names may stand
// for one number (allow_alias): value() knows each, and name() gives the
// first, as protojson does. Both have their names in a match: a constant
// of the generator's own could be one of the enum's.
func enumFile(ns string, e protoreflect.EnumDescriptor) File {
	cls := className(e)
	var b, values, names bytes.Buffer
	header(&b, ns, e.ParentFile().Path())
	fmt.Fprintf(&b, "/** %s */\nfinal class %s\n{\n", e.FullName(), cls)
	named := map[protoreflect.EnumNumber]bool{}
	vs := e.Values()
	for i := range vs.Len() {
		name, number := vs.Get(i).Name(), vs.Get(i).Number()
		fmt.Fprintf(&b, "    public const %s = %d;\n", safeName(string(name)), number)
		fmt.Fprintf(&values, "            '%s' => %d,\n", name, number)
		if !named[number] {
			fmt.Fprintf(&names, "            %d => '%s',\n", number, name)
		}
		named[number] = true
	}
	fmt.Fprintf(&b, `
    /** The number for a protojson enum value (its name, or a number). */
    public static function value(int|string $v): int
    {
        return is_int($v) ? $v : match ($v) {
%s            default => throw new \UnexpectedValueException("unknown %s value $v"),
        };
    }

    /** The name of a number (its first), or the number as text when it has none. */
    public static function name(int $v): string
    {
        return match ($v) {
%s            default => (string) $v,
        };
    }
}
`, values.String(), e.FullName(), names.String())
	return File{Path: filePath(ns, cls), Content: b.String()}
}
