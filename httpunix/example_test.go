// Copyright (c) 2026 T Kalus.

package httpunix_test

import (
	"fmt"
	"strings"

	"tkalus.dev/mostly-harmless/httpunix"
)

// ExampleNewClient demonstrates creating a client and building an http+unix URL.
func ExampleNewClient() {
	client, location := httpunix.NewClient("/tmp/example.sock")
	_, usesUnixTransport := client.Transport.(*httpunix.Transport)

	url := httpunix.URL(location, "/hello")

	fmt.Println(usesUnixTransport)
	fmt.Println(strings.HasPrefix(url, "http+unix://"))

	// Output:
	// true
	// true
}
