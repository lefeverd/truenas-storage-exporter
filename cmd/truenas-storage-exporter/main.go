// Command truenas-storage-exporter exports TrueNAS storage health to Prometheus. It runs inside
// a privileged container with `pid: host` and reads the host with the host's own tools.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/lefeverd/truenas-storage-exporter/internal/exporter"
	"github.com/lefeverd/truenas-storage-exporter/internal/host"
	"github.com/lefeverd/truenas-storage-exporter/internal/selftest"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	smartctlPath    = "/usr/sbin/smartctl"
	smartctlTimeout = 120 * time.Second
)

func main() {
	listenAddress := flag.String("web.listen-address", ":9635", "Address to serve /metrics on.")
	selftestInterval := flag.Duration("selftest.interval", 30*time.Minute, "How often to read the disks' SMART self-test logs.")
	showVersion := flag.Bool("version", false, "Print the version and exit.")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger, *listenAddress, *selftestInterval); err != nil {
		logger.Error("exiting", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, listenAddress string, selftestInterval time.Duration) error {
	if selftestInterval <= 0 {
		return fmt.Errorf("--selftest.interval must be positive, got %s", selftestInterval)
	}
	logger.Info("starting", "version", version, "listen_address", listenAddress, "selftest_interval", selftestInterval)

	reg := prometheus.NewRegistry()
	reg.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	exp := exporter.New(reg, logger, time.Now)

	smartctl := host.Command{Path: smartctlPath, Timeout: smartctlTimeout, Logger: logger}
	selftestCollector := selftest.NewCollector(smartctl, logger)
	if err := exp.Add(selftestCollector); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup
	wg.Go(func() { exp.Loop(ctx, selftestCollector, selftestInterval) })

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(reg, promhttp.HandlerOpts{}))
	server := &http.Server{Addr: listenAddress, Handler: mux, ReadHeaderTimeout: 10 * time.Second}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()

	select {
	case err := <-serveErr:
		stop()
		wg.Wait()
		return err
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := server.Shutdown(shutdownCtx)
	wg.Wait() // a running smartctl is killed through ctx
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
