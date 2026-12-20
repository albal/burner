// Command burner-collector is the reference Collector: it accepts Report
// messages over HTTP and writes them to disk, one directory per Run ID.
//
// The Collector speaks plain HTTP and must sit on the lane's own network.
package main

import (
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"

	"github.com/albal/burner/internal/collector"
)

func main() {
	listen := flag.String("listen", ":8080", "address to listen on")
	dir := flag.String("dir", "reports", "directory to write Reports to")
	flag.Parse()

	if err := os.MkdirAll(*dir, 0o755); err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	// Tests (and operators using port 0) read the bound address from here.
	fmt.Printf("listening on http://%s\n", ln.Addr())

	c := &collector.Collector{Dir: *dir}
	log.Fatal(http.Serve(ln, c.Handler()))
}
