package routes

import (
	"go.laravel.com/config"
	"go.laravel.com/routing"

	"app/handlers/notes"
)

func API(route *routing.Router, _ *config.Config) {
	route.Get("/notes", notes.Index).Name("notes.index")
	route.Post("/notes", notes.Store).Name("notes.store")
	route.Get("/notes/{id}", notes.Show).Name("notes.show")
	route.Delete("/notes/{id}", notes.Destroy).Name("notes.destroy")
}
