package test

import (
	"os/exec"
	"testing"
)

// A plain object's properties are read as json_encode() reads them: a
// JsonSerializable inside it that adds properties to it while it is packed
// changes a copy, and what crosses is the object as it was.
func TestAnObjectThatChangesWhileItIsPacked(t *testing.T) {
	needsNative(t)
	script := `
$o = new stdClass;
$o->a = new class($o) implements JsonSerializable {
    public function __construct(private stdClass $p) {}
    public function jsonSerialize(): mixed {
        for ($i = 0; $i < 64; $i++) { $this->p->{"k$i"} = $i; }
        return 1;
    }
};
$o->b = 2;
$got = Cairo\Native::call('probe.echo', ['v' => $o]);
echo json_encode($got);`
	out, err := exec.Command(cairoBin, "php", "-r", script).CombinedOutput()
	if err != nil || string(out) != `{"v":{"a":1,"b":2}}` {
		t.Errorf("got %s, %v; want the object as it was when packing began", out, err)
	}
}

// An array is held while it is packed: a JsonSerializable inside it that
// grows it through a reference writes a copy of its own, and what crosses is
// the array as it was.
func TestAnArrayThatGrowsWhileItIsPacked(t *testing.T) {
	needsNative(t)
	script := `
$inner = [];
$inner[] = new class implements JsonSerializable {
    public function jsonSerialize(): mixed {
        global $inner;
        for ($i = 0; $i < 64; $i++) { $inner[] = str_repeat('x', 64); }
        return 'grown';
    }
};
$inner[] = 'tail';
$got = Cairo\Native::call('probe.echo', ['v' => &$inner]);
echo json_encode($got), ' ', count($inner);`
	out, err := exec.Command(cairoBin, "php", "-r", script).CombinedOutput()
	if err != nil || string(out) != `{"v":["grown","tail"]} 66` {
		t.Errorf("got %s, %v; want the array as it was when packing began, and the app's array grown", out, err)
	}
}
