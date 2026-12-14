// Command relay-desktop is the Relay app: one window over Relay's own core,
// its database and the providers installed on this Mac.
package main

import (
	"log"

	"github.com/AMohamed0/relay/internal/app"
)

func main() {
	if err := app.Run(app.Options{}); err != nil {
		log.Fatal(err)
	}
}
