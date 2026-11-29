// Command recall-agent watches local screenshot directories and uploads to RecallVault.
package main

import (
	"flag"
	"log/slog"
	"os"
)

func main() {
	watchDir := flag.String("watch-dir", "", "screenshot directory to monitor")
	endpoint := flag.String("endpoint", "http://localhost:8080", "RecallVault server URL")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	logger.Info("recall-agent skeleton initialized", "watch_dir", *watchDir, "endpoint", *endpoint)
}
