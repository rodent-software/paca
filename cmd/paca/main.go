// Command paca is the portable Go implementation.
package main

import (
	"os"

	"rodent.software/paca/internal/cli"
)

func main() {
	cli.Main(os.Args[1:])
}
