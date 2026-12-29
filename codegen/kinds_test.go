package codegen

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// runGenerated generates the classes of a .proto file, has PHP check each
// and returns what code prints with the classes loaded on demand.
func runGenerated(t *testing.T, proto, code string) string {
	t.Helper()
	php := phpBinary(t)
	files, err := Generate([]string{proto}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := Write(dir, files); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if out, err := exec.Command(php, "-l", filepath.Join(dir, f.Path)).CombinedOutput(); err != nil {
			t.Fatalf("php -l %s: %s\n%s", f.Path, out, f.Content)
		}
	}
	script := filepath.Join(dir, "test.php")
	if err := os.WriteFile(script, []byte("<?php\ndeclare(strict_types=1);\nrequire __DIR__ . '/autoload.php';\n"+code), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(php, script).CombinedOutput()
	if err != nil {
		t.Fatalf("php: %v: %s", err, out)
	}
	return string(out)
}

// Several names may stand for one number: each is read, the first is the
// number's name, and no name is one that the class needs for itself.
func TestEnumWithAliases(t *testing.T) {
	p := protoFile(t, "level.proto", `package shop;
enum Level { option allow_alias = true; NONE = 0; LEVEL_LOW = 1; LEVEL_MIN = 1; NAMES = 2; NUMBERS = 3; class = 4; NEG = -1; }
message Item { Level level = 1; }
`)
	got := runGenerated(t, p, `
use Shop\{Item, Level};
foreach (['LEVEL_LOW', 'LEVEL_MIN', 'NAMES', 'NUMBERS', 'class', 'NEG', 7] as $v) {
    echo $n = Item::fromArray(['level' => $v])->level, ' ', Level::name($n), "\n";
}
try {
    Level::value('level_low');
} catch (UnexpectedValueException $e) {
    echo $e->getMessage();
}
`)
	const want = "1 LEVEL_LOW\n1 LEVEL_LOW\n2 NAMES\n3 NUMBERS\n4 class\n-1 NEG\n7 7\nunknown shop.Level value level_low"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// protojson writes the floats that JSON has no number for as strings. They
// are floats in a message, alone, in a list and in a map.
func TestFloatsThatAreNoNumbers(t *testing.T) {
	p := protoFile(t, "m.proto", "package shop;\nmessage M { double a = 1; optional float b = 2; repeated double c = 3; map<string, float> d = 4; }\n")
	got := runGenerated(t, p, `
$m = Shop\M::fromArray(['a' => 'NaN', 'b' => '-Infinity', 'c' => ['Infinity', 1, '2.5'], 'd' => ['x' => 'NaN', 'y' => 0.5]]);
var_dump(is_nan($m->a), $m->b, $m->c === [INF, 1.0, 2.5], is_nan($m->d['x']), $m->d['y']);
$out = $m->toArray();
var_dump(is_nan($out['a']), $out['b'] === -INF, $out['c'][0] === INF);
`)
	const want = "bool(true)\nfloat(-INF)\nbool(true)\nbool(true)\nfloat(0.5)\nbool(true)\nbool(true)\nbool(true)\n"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// PHP has no property $this: such a field has the prefix that a reserved
// word gets, and its own name on the wire.
func TestFieldNamedThis(t *testing.T) {
	p := protoFile(t, "m.proto", "package shop;\nmessage M { string this = 1; string other = 2 [json_name = \"this-\"]; }\n")
	got := runGenerated(t, p, `
$m = new Shop\M(PBthis: 'a', other: 'b');
echo json_encode($m->toArray()), Shop\M::fromArray(['this' => 'c'])->PBthis;
`)
	if want := `{"this":"a","this-":"b"}c`; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// What would be one class, one file or one method to PHP is refused with
// both names, and not written over each other.
func TestNamesThatAreOneToPHP(t *testing.T) {
	for body, want := range map[string]string{
		"message URL { string a = 1; }\nmessage Url { string b = 1; }\n":                                 "shop.URL of m.proto and shop.Url of m.proto would be one PHP class",
		"message A_B { string a = 1; }\nmessage A { message B { string b = 1; } }\n":                     "shop.A_B of m.proto and shop.A.B of m.proto would be one PHP class",
		"message M {}\nservice S { rpc Get (M) returns (M); rpc get (M) returns (M); }\n":                "shop.S: the method get would be one PHP method with Get",
		"message M {}\nservice S { rpc __construct (M) returns (M); }\n":                                 "shop.S: the method __construct would be one PHP method with the client's constructor",
		"message SClient {}\nmessage PBSClient {}\nservice S { rpc Get (SClient) returns (SClient); }\n": "shop.PBSClient of m.proto and shop.S of m.proto would be one PHP class",
	} {
		_, err := Generate([]string{protoFile(t, "m.proto", "package shop;\n"+body)}, Options{})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}

// A file that is given twice, and one that another one imports, is written
// once.
func TestAFileGivenTwice(t *testing.T) {
	p := protoFile(t, "m.proto", "package shop;\nmessage M { string a = 1; }\n")
	files, err := Generate([]string{p, p}, Options{})
	if err != nil || len(files) != 2 {
		t.Errorf("%d files, %v: want the class and autoload.php", len(files), err)
	}
}

// A message keeps its name beside a service whose generated class would
// have it, and both classes are there.
func TestMessageNamedAsAServicesClient(t *testing.T) {
	p := protoFile(t, "m.proto", `package shop;
message OrderClient { string name = 1; }
service Order { rpc Get (OrderClient) returns (OrderClient); }
`)
	files, err := Generate([]string{p}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	want := []string{"Shop/OrderClient.php", "Shop/OrderInterface.php", "Shop/OrderProto.php", "Shop/PBOrderClient.php", "autoload.php"}
	if !slices.Equal(paths, want) {
		t.Fatalf("got %v, want %v", paths, want)
	}
	got := runGenerated(t, p, `
echo (new Shop\OrderClient('a'))->name, (new ReflectionMethod(Shop\PBOrderClient::class, 'Get'))->getReturnType();
`)
	if got != `aShop\OrderClient` {
		t.Errorf("got %q", got)
	}
}

// A method's message of a google.protobuf type is what protojson has for
// it: an array for a Struct, a string for a Timestamp. The types say so.
func TestMethodsWithKnownTypes(t *testing.T) {
	got := runGenerated(t, "testdata/known.proto", `
foreach (['Store', 'Name', 'Later', 'Ping'] as $method) {
    foreach (['KnownInterface', 'KnownClient'] as $class) {
        $m = new ReflectionMethod('Known\V1\\' . $class, $method);
        echo $class, ' ', $method, ' ', $m->getParameters()[0]->getType(), ' ', $m->getReturnType(), "\n";
    }
}
`)
	const want = `KnownInterface Store array array
KnownClient Store array array
KnownInterface Name mixed mixed
KnownClient Name mixed mixed
KnownInterface Later mixed mixed
KnownClient Later mixed mixed
KnownInterface Ping array array
KnownClient Ping array array
`
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
