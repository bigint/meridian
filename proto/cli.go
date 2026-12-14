package proto

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
)

// badConfig is a wrong setting, which starting again won't fix.
type badConfig struct {
	err error
}

func (e *badConfig) Error() string {
	return e.err.Error()
}

func (e *badConfig) Unwrap() error {
	return e.err
}

// BadConfig marks err as a wrong setting, so the command exits ExitConfig (78).
func BadConfig(err error) error {
	return &badConfig{err: err}
}

// ExitCode is the code a command that ended with err exits with: ExitConfig for a BadConfig, 1 for
// any other error. It logs err first, or prints it when logging is not set up.
func ExitCode(binary string, err error) int {
	if err == nil {
		return 0
	}
	code := 1
	if _, ok := errors.AsType[*badConfig](err); ok {
		code = ExitConfig
	}
	if announcer != nil {
		slog.Error(binary+" stopped", "error", err.Error())
	} else {
		fmt.Fprintf(os.Stderr, "%s: %v\n", binary, err)
	}
	return code
}
