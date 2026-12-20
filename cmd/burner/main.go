// Command burner is the Stage B controller: it reads the kernel command line,
// runs the Profile's tests and delivers Reports.
package main

import (
	"context"
	"flag"
	"fmt"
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

	ctx := operatorStop()
	os.Exit(controller.Run(ctx, controller.Options{
		Root:    sysroot.Root(*root),
		Log:     os.Stderr,
		Console: os.Stdout,
		Retry:   retry,
	}))
}

// operatorStop returns a context cancelled by the first SIGTERM or SIGINT: an
// operator stop. The controller then ends the Run as ABORT and still delivers
// its final Report and takes the end-of-Run action. A second signal kills the
// controller at once.
func operatorStop() context.Context {
	ctx, cancel := context.WithCancelCause(context.Background())
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		sig := <-sigs
		signal.Stop(sigs) // the next signal has its default effect
		name := map[os.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT"}[sig]
		cancel(fmt.Errorf("%w: received %s", controller.ErrOperatorStop, name))
	}()
	return ctx
}
