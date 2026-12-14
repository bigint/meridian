// Command meridian-node runs on every server: it deploys units, keeps the firewall, and observes
// the server.
package main

import "os"

func main() {
	os.Exit(run(os.Args[1:]))
}
