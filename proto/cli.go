package proto

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
)

// Exit is how a command failed. Config marks a wrong setting, which starting again won't fix: it
// exits ExitConfig (78). Any other error exits 1.
type Exit struct {
	Config bool
	Err    error
}

func (e *Exit) Error() string {
	return e.Err.Error()
}

func (e *Exit) Unwrap() error {
	return e.Err
}

// BadConfig marks err as a wrong setting, so the command exits ExitConfig.
func BadConfig(err error) error {
	return &Exit{Config: true, Err: err}
}

// ExitCode is the code a command that ended with err exits with; it logs err first, or prints it
// when logging is not set up.
func ExitCode(binary string, err error) int {
	if err == nil {
		return 0
	}
	code := 1
	var exit *Exit
	if errors.As(err, &exit) && exit.Config {
		code = ExitConfig
	}
	if loggingSet {
		slog.Error(binary+" stopped", "error", err.Error())
	} else {
		fmt.Fprintf(os.Stderr, "%s: %v\n", binary, err)
	}
	return code
}
