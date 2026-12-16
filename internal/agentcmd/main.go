// Command paca-agent is Paca's guest-side agent.
package agentcmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"

	"rodent.software/paca/internal/agent"
	"rodent.software/paca/internal/protocol"
)

func Main() {
	port := flag.Uint("port", protocol.DefaultPort, "agent port (vsock port; HvSocket ignores it)")>>>>>>> a0976b7 (runtime: add Windows amd64 guests on Linux KVM)
	once := flag.Bool("once", false, "serve one connection and exit")
	showVersion := flag.Bool("version", false, "print the agent version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("paca-agent " + agentBuildVersion())
		return
	}

	if handled, err := maybeRunService(uint32(*port), *once); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, "paca-agent service:", err)
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	logger := log.New(os.Stderr, "paca-agent: ", 0)
	if err := serve(ctx, uint32(*port), *once, logger); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "paca-agent:", err)
		os.Exit(1)
	}
}

func listenForService(port uint32) (net.Listener, error) {
	return agent.Listen(port)
}

func serve(ctx context.Context, port uint32, once bool, logger *log.Logger) error {
	listener, err := agent.Listen(port)
	if err != nil {
		return err
	}
	defer listener.Close()
	return serveListener(ctx, listener, once, logger)
}

func serveListener(ctx context.Context, listener net.Listener, once bool, logger *log.Logger) error {

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = listener.Close()
		case <-done:
		}
	}()

	logger.Printf("listening on %s", listener.Addr())
	server := &agent.Server{
		Adapter: agent.NewAdapter(),
		Logger:  logger,
	}
	return server.ListenAndServe(ctx, listener, once)
}
