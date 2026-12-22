package feature_test

import (
	"testing"

	"app/tests"
)

func TestNotesLifecycleInLaravelForGo(t *testing.T) {
	client := tests.New(t)

	client.Get("/up").AssertOK()
	client.Get("/").AssertOK().AssertSee("Migrated to Laravel for Go.")
	client.GetJSON("/api/notes").AssertOK().AssertJSONCount("items", 0)

	created := client.PostJSON("/api/notes", map[string]string{"title": "¡Hola Laravel Go!"}).
		AssertCreated().
		AssertJSONPath("title", "¡Hola Laravel Go!")

	id := created.JSON[map[string]any]()["id"].(string)
	client.GetJSON("/api/notes/"+id).AssertOK().AssertJSONPath("title", "¡Hola Laravel Go!")
	client.Delete("/api/notes/" + id).AssertNoContent()
	client.GetJSON("/api/notes/" + id).AssertNotFound()
}
