package appconfig

import "fmt"

// Error is a problem in a config file, located by file and line so the
// message can be shown as-is in a terminal or in the Meridian UI.
type Error struct {
	File    string
	Line    int // 0 when the problem is not tied to a line
	Message string
}

func (e *Error) Error() string {
	if e.Line == 0 {
		return fmt.Sprintf("%s: %s", e.File, e.Message)
	}
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Message)
}
