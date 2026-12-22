package bootstrap

import (
	laravel "go.laravel.com"

	goanything "github.com/erwin-rs/go-anything/laravel"

	"app/routes"
)

// Options wires the Laravel for Go application, including optional Strangler Fig
// support via github.com/erwin-rs/go-anything/laravel when GO_ANYTHING_LEGACY_URL
// is configured.
func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{
			goanything.New(func(cfg *goanything.Config) {
				cfg.RouteHeader = "-"
				cfg.Units = []goanything.Unit{
					{ID: "notes-api", Prefixes: []string{"/api/notes"}, EnabledByDefault: true},
				}
			}),
		},
		Routes: laravel.Routes{
			Web:    routes.Web,
			API:    routes.API,
			Health: "/up",
		},
	}
}
