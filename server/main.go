// Command meridian serves Meridian, a self-hosted platform for your apps, and has a few commands
// for whoever runs it.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/bigint/meridian/proto"
)

// exitUsage is the code a wrong command line exits with, as the flag package uses.
const exitUsage = 2

const commandList = `Commands:
  serve           serve Meridian (the default)
  setup-code      print the code that opens first run
  join-token      make a one-time join token for a server with these roles and print it
  reset-password  set a user's password from stdin and sign out their sessions
  types           print the API's types as TypeScript
  healthcheck     exit 0 when this server's /up answers 200, else 1

Run 'meridian <command> -h' for a command's own help.
`

func main() {
	os.Exit(run(os.Args[1:]))
}

// run runs the command line and gives the exit code.
func run(args []string) int {
	flags := flag.NewFlagSet("meridian", flag.ContinueOnError)
	version := flags.Bool("version", false, "print the version and exit")
	flags.Usage = func() {
		out := flags.Output()
		fmt.Fprint(out, "Usage: meridian [-version] [command]\n\n")
		fmt.Fprint(out, "Meridian, a self-hosted platform for your apps. With no command, it serves.\n\n")
		fmt.Fprint(out, commandList)
		fmt.Fprint(out, "\nFlags:\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if *version {
		fmt.Printf("meridian %s\n", proto.Version())
		return 0
	}
	if flags.NArg() == 0 {
		return runServe()
	}
	name, rest := flags.Arg(0), flags.Args()[1:]
	switch name {
	case "serve":
		cmd := newCommand("serve", "serve", "Serves Meridian. It is the default when no command is given.")
		if code, ok := cmd.parse(rest, 0); !ok {
			return code
		}
		return runServe()
	case "setup-code":
		cmd := newCommand("setup-code", "setup-code", "Prints the code that opens first run.")
		if code, ok := cmd.parse(rest, 0); !ok {
			return code
		}
		return setupCode()
	case "join-token":
		cmd := newCommand("join-token", "join-token -roles R[,R...]",
			"Makes a one-time join token for a server with these roles and prints it.")
		roles := cmd.flags.String("roles", "", "the server's `roles`, comma-separated: control, builder, node")
		if code, ok := cmd.parse(rest, 0); !ok {
			return code
		}
		if *roles == "" {
			return cmd.usageError("-roles is required")
		}
		return joinToken(*roles)
	case "reset-password":
		cmd := newCommand("reset-password", "reset-password <email>",
			"Sets the password of the user with this email address from stdin and signs out their sessions.")
		if code, ok := cmd.parse(rest, 1); !ok {
			return code
		}
		return resetPassword(cmd.flags.Arg(0))
	case "types":
		cmd := newCommand("types", "types", "Prints the API's types as TypeScript.")
		if code, ok := cmd.parse(rest, 0); !ok {
			return code
		}
		return printTypes()
	case "healthcheck":
		cmd := newCommand("healthcheck", "healthcheck", "Exits 0 when this server's /up answers 200, else 1.")
		if code, ok := cmd.parse(rest, 0); !ok {
			return code
		}
		return healthcheck()
	}
	fmt.Fprintf(flags.Output(), "unknown command %q\n", name)
	flags.Usage()
	return exitUsage
}

// command is one command's own flags and help.
type command struct {
	flags *flag.FlagSet
}

func newCommand(name, usage, about string) command {
	flags := flag.NewFlagSet("meridian "+name, flag.ContinueOnError)
	flags.Usage = func() {
		out := flags.Output()
		fmt.Fprintf(out, "Usage: meridian %s\n\n%s\n", usage, about)
		hasFlags := false
		flags.VisitAll(func(*flag.Flag) { hasFlags = true })
		if hasFlags {
			fmt.Fprint(out, "\nFlags:\n")
			flags.PrintDefaults()
		}
	}
	return command{flags: flags}
}

// parse reads the command's flags and expects want arguments after them. When it is false the
// command line ends here, with code: 0 after -h, else exitUsage.
func (c command) parse(args []string, want int) (code int, ok bool) {
	if err := c.flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, false
		}
		return exitUsage, false
	}
	switch got := c.flags.NArg(); {
	case got > want:
		return c.usageError(fmt.Sprintf("unexpected argument %q", c.flags.Arg(want))), false
	case got < want:
		return c.usageError("missing an argument"), false
	}
	return 0, true
}

// usageError says what was wrong with the command line, shows the help, and is exitUsage.
func (c command) usageError(problem string) int {
	fmt.Fprintln(c.flags.Output(), problem)
	c.flags.Usage()
	return exitUsage
}
