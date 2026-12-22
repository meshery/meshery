package main

import (
	"fmt"
	"log"
	"net"
	"net/http"

	"github.com/docker/meshery-extension/vm/proxy"
	"github.com/sirupsen/logrus"
)

var (
	MesheryServerHost = "http://host.docker.internal:9081"
	Port              = "7877"
	// BindAddress keeps the proxy on loopback: it must never be reachable
	// from the LAN.
	BindAddress = "127.0.0.1"
)

func main() {
	secret, err := proxy.NewSecret()
	if err != nil {
		log.Fatal(err)
	}

	serveAt := fmt.Sprintf("%s:%s", BindAddress, Port)
	ln, err := net.Listen("tcp", serveAt)
	if err != nil {
		log.Fatal(err)
	}

	handler := proxy.New(secret)
	logrus.New().Infof("Starting listening on %s \n", serveAt)
	if err := http.Serve(ln, handler); err != nil {
		log.Fatal("ListenAndServe:", err)
	}
}
