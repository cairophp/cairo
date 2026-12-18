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
