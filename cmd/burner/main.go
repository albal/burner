// Command burner is the Stage B controller: it reads the kernel command line,
// runs the Profile's tests and delivers Reports.
package main

import (
	"context"
	"flag"
	"os"
	"os/signal"
	"syscall"

	"github.com/albal/burner/internal/controller"
	"github.com/albal/burner/internal/sysroot"
)

func main() {
	root := flag.String("root", "/", "system-files root (procfs, sysfs, SMBIOS); override to run against a fake machine")
	retryWindow := flag.Duration("report-retry-window", controller.DefaultRetry.Window, "how long to keep retrying an undelivered Report")
	retryBackoff := flag.Duration("report-retry-backoff", controller.DefaultRetry.InitialBackoff, "delay before the first Report delivery retry; doubles after each failure")
	flag.Parse()

	retry := controller.DefaultRetry
	retry.Window, retry.InitialBackoff = *retryWindow, *retryBackoff

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(controller.Run(ctx, controller.Config{
		Root:    sysroot.Root(*root),
		Log:     os.Stderr,
		Console: os.Stdout,
		Retry:   retry,
	}))
}
