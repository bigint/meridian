// Command child stands in for the Next.js server in the supervisor tests: it
// answers 200 on 127.0.0.1:$PORT and exits when its stdin closes.
package main

import (
	"io"
	"net/http"
	"os"
)

func main() {
	go func() {
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	})
	if err := http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil); err != nil {
		os.Exit(1)
	}
}
