// meridian-builder builds Meridian's deployments with BuildKit.
package main

import "os"

func main() {
	os.Exit(runCLI(os.Args[1:]))
}
