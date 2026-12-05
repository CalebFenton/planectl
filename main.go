// Command planectl reads and changes work items in a self-hosted Plane
// workspace.
package main

import (
	"os"

	"github.com/CalebFenton/planectl/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
