// Command child stands in for the Next.js server in the supervisor tests: it
// answers 200 on 127.0.0.1:$PORT, and exits when its stdin closes, as
// start.mjs does.
// /break makes every later request answer 500 and /mend undoes it.
package main

import (
	"io"
	"net/http"
	"os"
	"sync/atomic"
)

func main() {
	go func() {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	// After /break every request answers 500, until /mend.
	var broken atomic.Bool
	http.HandleFunc("/break", func(w http.ResponseWriter, r *http.Request) { broken.Store(true) })
	http.HandleFunc("/mend", func(w http.ResponseWriter, r *http.Request) { broken.Store(false) })
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if broken.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		io.WriteString(w, "ok")
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil); err != nil {
		os.Exit(1)
	}
}
