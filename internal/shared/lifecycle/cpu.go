package lifecycle

import (
	"log/slog"
	"os"
	"runtime"
)

// CPU is the startup log's record of how many CPUs the process uses.
// gomaxprocs is what the runtime took from the container's CPU limit; the two
// variables are there because either can override it. The group has no name, so
// they join the line's own attributes.
func CPU() slog.Attr {
	procs := runtime.GOMAXPROCS(0) //nolint:forbidigo // 0 reads the value, it sets nothing
	return slog.Group("",
		slog.Int("gomaxprocs", procs),
		slog.String("gomaxprocs_env", os.Getenv("GOMAXPROCS")),
		slog.String("godebug_env", os.Getenv("GODEBUG")))
}
