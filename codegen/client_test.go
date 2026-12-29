package codegen

import (
	"encoding/base64"
	"regexp"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

// Each service gets a typed client with one method per unary RPC and the
// descriptors of its file and imports, which are in a class that the server
// finds through the attribute of the service's interface.
func TestServiceClient(t *testing.T) {
	files, err := Generate([]string{"testdata/shop.proto"}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	content := map[string]string{}
	for _, f := range files {
		content[f.Path] = f.Content
	}
	src := content["Shop/V1/OrdersClient.php"]
	for _, want := range []string{
		`public function Get(\Shop\V1\Order $request, array $options = []): \Shop\V1\Order`,
		`$this->client->call('/shop.v1.Orders/Get', $request->toArray(), $options)`,
		`public function Watch(\Shop\V1\Order $request, array $options = []): \Cairo\Grpc\ClientStream`,
		`public const DESCRIPTORS = OrdersProto::DESCRIPTORS;`,
	} {
		if !strings.Contains(src, want) {
			t.Fatalf("missing %q in:\n%s", want, src)
		}
	}
	if face := content["Shop/V1/OrdersInterface.php"]; !strings.Contains(face, "#[\\Cairo\\Grpc\\Service('shop.v1.Orders', OrdersProto::class)]\ninterface OrdersInterface") {
		t.Fatalf("no attribute on the interface:\n%s", face)
	}
	src = content["Shop/V1/OrdersProto.php"]
	if want := `'Watch' => [\Shop\V1\Order::class, \Shop\V1\Order::class],`; !strings.Contains(src, want) {
		t.Fatalf("missing %q in:\n%s", want, src)
	}
	var b64 strings.Builder
	for _, m := range regexp.MustCompile(`'([A-Za-z0-9+/=]+)'`).FindAllStringSubmatch(strings.SplitN(strings.SplitN(src, "DESCRIPTORS = ", 2)[1], ";", 2)[0], -1) {
		b64.WriteString(m[1])
	}
	raw, err := base64.StdEncoding.DecodeString(b64.String())
	if err != nil {
		t.Fatal(err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	reg, err := protodesc.NewFiles(&set)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.FindDescriptorByName("shop.v1.Orders"); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.FindFileByPath("google/protobuf/timestamp.proto"); err != nil {
		t.Fatal(err)
	}
}
