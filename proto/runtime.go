package proto

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
)

// version is read at run time, not compiled in, so a release build reuses main's compile.
var version = sync.OnceValue(func() string {
	text := strings.TrimSpace(os.Getenv("MERIDIAN_VERSION"))
	if text == "" {
		return "dev"
	}
	return text
})

// Version is MERIDIAN_VERSION, or `dev` when it is not set.
func Version() string {
	return version()
}

// EnvSet is an environment variable that is set and not empty.
func EnvSet(name string) (string, bool) {
	value := os.Getenv(name)
	return value, value != ""
}

// ExitInterrupted is 128 + SIGINT, as a shell reports an interrupted command.
const ExitInterrupted = 130

// ExitConfig is `EX_CONFIG`: the installer's units don't restart on it.
const ExitConfig = 78

// Set once by InitLoggingTo, first thing, before anything logs.
var (
	loggingSet bool
	announcer  *slog.Logger
)

// InitLogging sets up logging to stdout. Call it once, first thing.
func InitLogging() {
	InitLoggingTo(os.Stdout)
}

// InitLoggingTo sets up logging to w: at the level MERIDIAN_LOG names (`debug`, `info`, `warn` or
// `error`; `info` when unset or unknown), as JSON with the keys `timestamp`, `level` and `message`
// when stdout is not a terminal, and as readable text when it is. Call it once, first thing.
func InitLoggingTo(w io.Writer) {
	level := logLevel(os.Getenv("MERIDIAN_LOG"))
	slog.SetDefault(slog.New(logHandler(w, level)))
	announcer = slog.New(logHandler(w, slog.LevelInfo))
	loggingSet = true
}

// Announce logs at info whatever MERIDIAN_LOG says: what a person must see to get in.
func Announce(msg string, args ...any) {
	if announcer == nil {
		slog.Info(msg, args...)
		return
	}
	announcer.Info(msg, args...)
}

func logLevel(text string) slog.Level {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	}
	return slog.LevelInfo
}

func logHandler(w io.Writer, level slog.Level) slog.Handler {
	if isTerminal(os.Stdout) {
		return slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})
	}
	return slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level, ReplaceAttr: jsonLogKeys})
}

// jsonLogKeys names the time `timestamp`, in UTC with microseconds, and the message `message`.
func jsonLogKeys(groups []string, attr slog.Attr) slog.Attr {
	if len(groups) > 0 {
		return attr
	}
	switch attr.Key {
	case slog.TimeKey:
		return slog.String("timestamp", attr.Value.Time().UTC().Format("2006-01-02T15:04:05.000000Z"))
	case slog.MessageKey:
		attr.Key = "message"
	}
	return attr
}

func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// ShutdownSignal is a context cancelled on the first SIGINT or SIGTERM. A second signal exits at
// once with ExitInterrupted, so a hung shutdown can still be stopped.
func ShutdownSignal() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-signals
		slog.Info("shutting down")
		cancel()
		<-signals
		slog.Warn("a second signal: exiting now")
		os.Exit(ExitInterrupted)
	}()
	return ctx
}
