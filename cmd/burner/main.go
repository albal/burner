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
	// Test overrides of the Profile's settings; zero keeps the Profile's.
	hbInterval := flag.Duration("heartbeat-interval", 0, "override the Heartbeat interval (tests)")
	hbTimeout := flag.Duration("heartbeat-timeout", 0, "override the missed-Heartbeat timeout the Collector applies (tests)")
	cpuDuration := flag.Duration("cpu-duration", 0, "override how long the CPU stress test runs (tests)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(controller.Run(ctx, controller.Config{
		Root:              sysroot.Root(*root),
		Log:               os.Stderr,
		HeartbeatInterval: *hbInterval,
		HeartbeatTimeout:  *hbTimeout,
		CPUDuration:       *cpuDuration,
	}))
}
