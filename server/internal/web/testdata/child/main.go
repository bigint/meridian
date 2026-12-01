// Command child stands in for the Next.js server in the supervisor tests: it
// reads the token from the first line of its stdin, as start.mjs does, then
// answers it with 200 on 127.0.0.1:$PORT, and exits when its stdin closes.
// /break makes every later request answer 500 and /mend undoes it.
package main

import (
	"bufio"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
)

func main() {
	stdin := bufio.NewReader(os.Stdin)
	line, err := stdin.ReadString('\n')
	if err != nil {
		os.Exit(1)
	}
	token := strings.TrimSuffix(line, "\n")
	go func() {
		io.Copy(io.Discard, stdin)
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
		io.WriteString(w, token)
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil); err != nil {
		os.Exit(1)
	}
}
