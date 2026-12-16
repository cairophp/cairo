package funcs

import (
	"net/http"
	"strings"
	"testing"
)

func TestRegisterRoute(t *testing.T) {
	was := sealed.Load()
	sealed.Store(false)
	t.Cleanup(func() { sealed.Store(was) })
	h := http.NotFoundHandler()
	RegisterRoute(Route{Name: "pages.home", Lang: Go, Handler: h})
	RegisterRoute(Route{Name: "pages.about", Lang: Rust, Handler: h})
	for want, r := range map[string]Route{
		"registered twice (a go route has the name)":   {Name: "pages.home", Lang: Rust, Handler: h},
		"registered twice (a rust route has the name)": {Name: "pages.about", Lang: Go, Handler: h},
		"is not a route name":                          {Name: "Pages.home", Lang: Go, Handler: h},
		"has no handler":                               {Name: "pages.none", Lang: Go},
		"has no language":                              {Name: "pages.what", Handler: h},
	} {
		if msg := panics(func() { RegisterRoute(r) }); !strings.Contains(msg, want) {
			t.Errorf("%s: %q, want %q", r.Name, msg, want)
		}
	}
	if r, ok := RouteNamed("pages.about"); !ok || r.Lang != Rust {
		t.Errorf("pages.about: %v %v", r, ok)
	}
	if got := Routes(); len(got) != 2 || got[0].Name != "pages.about" {
		t.Errorf("routes: %v", got)
	}
	if msg := panics(func() { RegisterRoute(Route{Name: "pages.late", Lang: Go, Handler: h}) }); !strings.Contains(msg, "after the start") {
		t.Errorf("a route registered after the registry was read: %q", msg)
	}
}
