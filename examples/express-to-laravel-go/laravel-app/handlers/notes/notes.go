package notes

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.laravel.com/web"
)

// Persistence can be overridden via -ldflags in verify.sh to inject a
// deliberate regression and prove go-anything catches it.
var Persistence = "keep"

// Note represents a stored note resource.
type Note struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
}

var (
	mu    sync.RWMutex
	order []string
	store = make(map[string]Note)
)

const homeHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Notes App</title></head>
<body><h1>Notes</h1><p>Migrated to Laravel for Go.</p></body>
</html>`

func Home(_ *web.Request) *web.Response {
	return web.HTML(homeHTML)
}

func Index(_ *web.Request) *web.Response {
	mu.RLock()
	items := make([]Note, 0, len(order))
	for _, id := range order {
		if n, ok := store[id]; ok {
			items = append(items, n)
		}
	}
	mu.RUnlock()
	return web.JSON(map[string]any{"items": items})
}

func Store(r *web.Request) *web.Response {
	var body struct {
		Title string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return web.JSON(map[string]string{"error": "invalid json"}).WithStatus(http.StatusUnprocessableEntity)
	}
	title := strings.TrimSpace(body.Title)
	if title == "" || len(title) > 120 {
		return web.JSON(map[string]string{"error": "title is required (1..120 chars)"}).WithStatus(http.StatusUnprocessableEntity)
	}
	item := Note{
		ID:        newUUIDv4(),
		Title:     title,
		CreatedAt: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
	}
	if Persistence == "keep" {
		mu.Lock()
		order = append(order, item.ID)
		store[item.ID] = item
		mu.Unlock()
	}
	return web.Created(item)
}

func Show(r *web.Request) *web.Response {
	id := r.PathValue("id")
	mu.RLock()
	item, ok := store[id]
	mu.RUnlock()
	if !ok {
		return web.JSON(map[string]string{"error": "not found"}).WithStatus(http.StatusNotFound)
	}
	return web.JSON(item)
}

func Destroy(r *web.Request) *web.Response {
	id := r.PathValue("id")
	mu.Lock()
	_, ok := store[id]
	if ok {
		delete(store, id)
	}
	mu.Unlock()
	if !ok {
		return web.JSON(map[string]string{"error": "not found"}).WithStatus(http.StatusNotFound)
	}
	return web.NoContent()
}

func ResetForTests() {
	mu.Lock()
	clear(store)
	order = nil
	mu.Unlock()
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
