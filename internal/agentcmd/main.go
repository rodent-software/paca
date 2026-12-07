// Command paca-agent is Paca's guest-side agent.
package agentcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"

	"rodent.software/paca/internal/agent"
	"rodent.software/paca/internal/protocol"
)

func Main() {
	port := flag.Uint("port", protocol.DefaultPort, "vsock port to listen on")
	once := flag.Bool("once", false, "serve one connection and exit")
	flag.Parse()

	adapter := agent.NewAdapter()
	listener, err := agent.Listen(uint32(*port))
	if err != nil {
		fmt.Fprintln(os.Stderr, "paca-agent:", err)
		os.Exit(1)
	}
	defer listener.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logger := log.New(os.Stderr, "paca-agent: ", 0)
	logger.Printf("listening on vsock port %d", *port)
	server := &agent.Server{
		Adapter: adapter,
		Logger:  logger,
	}
	if err := server.ListenAndServe(ctx, listener, *once); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "paca-agent:", err)
		os.Exit(1)
	}
}
