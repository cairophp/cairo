package funcs

import (
	"strings"
	"testing"
)

func TestStubs(t *testing.T) {
	shape := "array{lat: float, lng: float}"
	got := Stubs([]Func{
		{Name: "geo.distance", Quick: true, Result: Float, ResultDoc: "float",
			Params: []Param{{Name: "from", Kind: Array, Doc: shape}, {Name: "to", Kind: Array, Doc: shape}}},
		{Name: "geo.find", Result: Array, ResultNull: true, ResultDoc: shape + "|null", Params: []Param{
			{Name: "q", Kind: String, Doc: "string"},
			{Name: "tags", Kind: Array, Null: true, Doc: "list<string>"},
			{Name: "limit", Kind: Int, Optional: true, Doc: "int"},
			{Name: "near", Kind: Array, Null: true, Optional: true, Doc: shape + "|null"},
			{Name: "more", Kind: Mixed, Null: true, Optional: true, Doc: "mixed"},
		}},
		{Name: "geo.list", Quick: true},
		{Name: "user_profile.v2.get", Params: []Param{}, Result: Bool, ResultDoc: "bool"},
		{Name: "ping", Quick: true, Params: []Param{}, Result: String, ResultNull: true, ResultDoc: "string"},
	})
	want := map[string]string{
		"Native/functions.php": "namespace Native;\n\n" +
			"/**\n * The native function ping. It runs on the calling thread.\n *\n * @throws \\Cairo\\NativeException when the function fails\n */\n" +
			"function ping(): ?string\n{\n}\n",
		"Native/Geo/functions.php": "namespace Native\\Geo;\n\n" +
			"/**\n * The native function geo.distance. It runs on the calling thread.\n *\n" +
			" * @param " + shape + " $from\n * @param " + shape + " $to\n * @throws \\Cairo\\NativeException when the function fails\n */\n" +
			"function distance(array|object $from, array|object $to): float\n{\n}\n\n" +
			"/**\n * The native function geo.find. The calling fiber is suspended while it runs.\n *\n" +
			" * @param list<string>|null $tags\n * @param " + shape + "|null $near\n * @return " + shape + "|null\n" +
			" * @throws \\Cairo\\NativeException when the function fails\n */\n" +
			"function find(string $q, array|object|null $tags, ?int $limit = null, array|object|null $near = null, mixed $more = null): ?array\n{\n}\n\n" +
			"// geo.list is \\Native\\Geo\\list(): PHP declares no function named by a word of its own,\n// so it has no stub. Call it by that full name.\n",
		"Native/UserProfile/V2/functions.php": "namespace Native\\UserProfile\\V2;\n\n" +
			"/**\n * The native function user_profile.v2.get. The calling fiber is suspended while it runs.\n *\n * @throws \\Cairo\\NativeException when the function fails\n */\n" +
			"function get(): bool\n{\n}\n",
	}
	if len(got) != len(want) {
		t.Errorf("%d files", len(got))
	}
	for path, text := range want {
		if got[path] != stubHead+text {
			t.Errorf("%s:\n%s\nwant:\n%s", path, strings.TrimPrefix(got[path], stubHead), text)
		}
	}
	if got := Signature(Func{Name: "geo.list"}); got != `Native\Geo\list($args)` {
		t.Errorf("the signature of a function that takes the array: %s", got)
	}
}
