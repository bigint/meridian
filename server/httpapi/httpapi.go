// Package httpapi is the plumbing every handler uses: routes whose code returns an error, the
// error answers, and helpers that read a request and write JSON.
package httpapi

import (
	"net/http"
	"strings"
)

// Handler is a route's code: it writes the response, or returns an error that WriteError
// answers.
type Handler func(w http.ResponseWriter, r *http.Request) error

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		WriteError(w, r, err)
	}
}

// Route is one ServeMux pattern with a method, such as "GET /api/projects/{id}", and its code.
type Route struct {
	Pattern string
	Handler Handler
}

type Routes []Route

// Mux is a ServeMux that lets the caller answer a path no route takes (notFound) and a path
// whose routes take other methods (wrongMethod). A GET route answers HEAD too.
type Mux struct {
	wrongMethod http.HandlerFunc

	mux   *http.ServeMux
	paths map[string]bool
}

func NewMux(notFound, wrongMethod http.HandlerFunc) *Mux {
	m := &Mux{wrongMethod: wrongMethod, mux: http.NewServeMux(), paths: map[string]bool{}}
	m.mux.HandleFunc("/", notFound)
	return m
}

// Add adds routes. Each route's path also gets a pattern with no method, which ServeMux picks
// only when no route of that path takes the request's method.
func (m *Mux) Add(routes Routes) {
	for _, route := range routes {
		m.mux.Handle(route.Pattern, route.Handler)
		_, path, ok := strings.Cut(route.Pattern, " ")
		if !ok || m.paths[path] {
			continue
		}
		m.paths[path] = true
		m.mux.HandleFunc(path, m.wrongMethod)
	}
}

func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mux.ServeHTTP(w, r)
}
