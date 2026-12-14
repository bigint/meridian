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

// Mux is a ServeMux that lets the caller answer a path no route takes (NotFound) and a path
// whose routes take other methods (WrongMethod). A GET route answers HEAD too.
type Mux struct {
	NotFound    http.HandlerFunc
	WrongMethod http.HandlerFunc

	mux   *http.ServeMux
	paths map[string]bool
}

func NewMux() *Mux {
	m := &Mux{mux: http.NewServeMux(), paths: map[string]bool{}}
	m.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if m.NotFound != nil {
			m.NotFound(w, r)
			return
		}
		ErrRouteNotFound.Respond(w)
	})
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
		m.mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			if m.WrongMethod != nil {
				m.WrongMethod(w, r)
				return
			}
			ErrWrongMethod.Respond(w)
		})
	}
}

func (m *Mux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mux.ServeHTTP(w, r)
}
