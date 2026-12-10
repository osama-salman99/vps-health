package main

import "os"

// The tests run on a made-up site.
func init() {
	os.Setenv("BASE_DOMAIN", "example.test")
	// The optional tabs are on in the tests.
	os.Setenv("HUB_ADDR", "10.99.0.2")
	dealsDir = os.TempDir()
}
