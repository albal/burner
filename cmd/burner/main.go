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
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(controller.Run(ctx, controller.Config{Root: sysroot.Root(*root), Log: os.Stderr}))
}
