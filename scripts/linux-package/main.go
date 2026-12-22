// Command linux-package builds one Linux guest asset archive for a release. It
// is invoked by scripts/package-linux-assets.sh with the embedded guest
// binaries available through the paca_embedded_agents build tag.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"rodent.software/paca/internal/linuxhcs"
)

func main() {
	var (
		arch        string
		scratchPath string
		repoURL     string
		outDir      string
	)
	flag.StringVar(&arch, "arch", "", "Linux guest architecture (amd64 or arm64)")
	flag.StringVar(&scratchPath, "scratch", "", "path to the blank ext4 scratch template")
	flag.StringVar(&repoURL, "repo", "", "Alpine repository URL (defaults to the release mirror)")
	flag.StringVar(&outDir, "out", "", "output directory for the asset archive")
	flag.Parse()
	if arch == "" || scratchPath == "" || outDir == "" {
		fmt.Fprintln(os.Stderr, "usage: linux-package -arch <amd64|arm64> -scratch <scratch.ext4> -out <dir> [-repo <url>]")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	path, err := linuxhcs.BuildBundle(ctx, linuxhcs.BundleOptions{
		Arch:        arch,
		OutDir:      outDir,
		ScratchPath: scratchPath,
		RepoURL:     repoURL,
		Client:      &http.Client{Timeout: 15 * time.Minute},
		Log:         func(message string) { fmt.Fprintln(os.Stderr, "linux-package:", message) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "linux-package:", err)
		os.Exit(1)
	}
	fmt.Println(path)
}
