package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/notes"
)

func Web(route *routing.Router, _ *config.Config) {
	route.Get("/", notes.Home).Name("home")
}
