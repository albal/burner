// Command burner-collector is the reference Collector: it accepts Report
// messages over HTTP (or HTTPS, given -tls-cert and -tls-key) and writes them
// to disk, one directory per Run ID.
//
// Plain HTTP is the default; a Collector speaking plain HTTP must sit on the
// lane's own network. See docs/collector.md.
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
	tlsCert := flag.String("tls-cert", "", "PEM server certificate; with -tls-key, serve HTTPS instead of plain HTTP")
	tlsKey := flag.String("tls-key", "", "PEM private key for -tls-cert")
	flag.Parse()

	if (*tlsCert == "") != (*tlsKey == "") {
		log.Fatal("-tls-cert and -tls-key must be given together")
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		log.Fatal(err)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	scheme := "http"
	if *tlsCert != "" {
		scheme = "https"
	}
	// Tests (and operators using port 0) read the bound address from here.
	fmt.Printf("listening on %s://%s\n", scheme, ln.Addr())

	srv := &http.Server{Handler: (&collector.Collector{Dir: *dir}).Handler()}
	if *tlsCert != "" {
		log.Fatal(srv.ServeTLS(ln, *tlsCert, *tlsKey))
	}
	log.Fatal(srv.Serve(ln))
}
