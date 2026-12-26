// Command tlsfront puts HTTPS in front of the CI's plain HTTP server: go
// refuses to send credentials over anything else.
// Usage: tlsfront <listen> <target> <cert.pem> <key.pem>
package main

import (
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
)

func main() {
	target, err := url.Parse(os.Args[2])
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(http.ListenAndServeTLS(os.Args[1], os.Args[3], os.Args[4], httputil.NewSingleHostReverseProxy(target)))
}
