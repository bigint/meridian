package kamalconfig

// Command is the unexported command builder, for the tests: the environment
// the process starts with, and its argv.
func Command(r *Runner) (env, argv []string) { return r.command() }
