package grpcserver

import (
	"fmt"

	"github.com/cairophp/cairo/internal/middleware"
	"github.com/cairophp/cairo/internal/servertls"
	"github.com/cairophp/cairo/internal/spec"
)

// Declaration is one `$app->grpc(':9000')` declaration.
type Declaration struct {
	Listen      string                   `json:"listen"`
	Protos      []string                 `json:"protos"`
	MaxDuration float64                  `json:"max_duration"`
	Reflection  bool                     `json:"reflection"` // $grpc->reflection()
	Services    []Service                `json:"services"`
	Middleware  []middleware.Declaration `json:"middleware"`
	// TLS is $grpc->tls(): nil serves gRPC without TLS.
	TLS *servertls.Declaration `json:"tls"`
}

// Service maps a fully qualified gRPC service name to a PHP handler id.
type Service struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	// Descriptors is the compiled .proto file that `cairo gen` wrote for the
	// service, a base64 FileDescriptorSet. Without it the service is one of
	// the declared .proto files.
	Descriptors string `json:"descriptors"`
}

// Declared reads the gRPC servers out of what server.php declared and checks
// them before anything is served. The listen addresses and handler ids they
// take go into claims.
func Declared(s *spec.Spec, claims *spec.Claims) ([]Declaration, error) {
	var decls []Declaration
	if err := s.Section("grpc", &decls); err != nil {
		return nil, err
	}
	for _, d := range decls {
		if err := claims.Listen(d.Listen); err != nil {
			return nil, err
		}
		if d.TLS != nil {
			if err := d.TLS.Validate(); err != nil {
				return nil, fmt.Errorf("grpc %s: %w", d.Listen, err)
			}
		}
		for _, sv := range d.Services {
			if sv.Descriptors == "" && len(d.Protos) == 0 {
				return nil, fmt.Errorf("gRPC server %s has the service %q but no ->proto(...) file: name the file, or register the class that implements the interface of `cairo gen` alone, ->service(MyService::class)", d.Listen, sv.Name)
			}
			if err := claims.Handler(sv.ID); err != nil {
				return nil, err
			}
		}
	}
	return decls, nil
}
