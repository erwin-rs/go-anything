package tests

import (
	"testing"

	"go.laravel.com/laraveltest"

	"app/bootstrap"
	"app/handlers/notes"
)

func New(t testing.TB, with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	notes.ResetForTests()
	return laraveltest.New(t, bootstrap.Options(), with...)
}
