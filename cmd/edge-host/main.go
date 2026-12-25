package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/chefzejia/spatialcue/internal/api"
	"github.com/chefzejia/spatialcue/internal/ledger"
	"github.com/chefzejia/spatialcue/internal/orchestrator"
	"github.com/chefzejia/spatialcue/internal/rtplane"
)

func main() {
	listen := flag.String("listen", ":8443", "HTTP listen address")
	udpListen := flag.String("udp-listen", ":7400", "UDP spatial safety listen address")
	dbPath := flag.String("db", "spatialcue.db", "SQLite WAL database path")
	casDir := flag.String("cas", "cas", "local CAS directory")
	opToken := flag.String("operator-token", "", "operator auth token (falls back to SPATIALCUE_OPERATOR_TOKEN)")
	maxPkgBytes := flag.Int64("max-package-bytes", 512*1024*1024, "external max package size policy in bytes")
	telemetryTTLM := flag.Int64("telemetry-ttl-ms", 10000, "host monotonic telemetry freshness TTL in ms")
	leaseMs := flag.Int64("lease-ms", 30000, "relative monotonic desired-state lease duration in ms")
	maxCAS := flag.Int("max-cas-concurrency", 8, "maximum concurrent CAS blob downloads")
	flag.Parse()

	token := *opToken
	if token == "" {
		token = os.Getenv("SPATIALCUE_OPERATOR_TOKEN")
	}
	if token == "" {
		fmt.Fprintln(os.Stderr, "edge-host: --operator-token or SPATIALCUE_OPERATOR_TOKEN is required (fail-closed)")
		os.Exit(1)
	}
	if err := os.MkdirAll(*casDir, 0o755); err != nil {
		log.Fatalf("create cas dir: %v", err)
	}

	ldg, err := ledger.Open(*dbPath)
	if err != nil {
		log.Fatalf("open ledger: %v", err)
	}
	defer func() { _ = ldg.Close() }()

	safety, err := rtplane.NewSafetyServer(*udpListen)
	if err != nil {
		log.Fatalf("start UDP safety server: %v", err)
	}
	safety.Start()
	defer func() { _ = safety.Close() }()

	rooms := rtplane.NewRoomManager()
	orch, err := orchestrator.New(ldg, safety, rooms, time.Duration(*telemetryTTLM)*time.Millisecond, *leaseMs)
	if err != nil {
		log.Fatalf("init orchestrator: %v", err)
	}
	srv, err := api.NewServer(api.Config{
		OperatorToken:     token,
		CASDir:            *casDir,
		MaxPackageBytes:   *maxPkgBytes,
		MaxCASConcurrency: *maxCAS,
		Ledger:            ldg,
		Orchestrator:      orch,
		Rooms:             rooms,
	})
	if err != nil {
		log.Fatalf("init api server: %v", err)
	}

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           srv,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		log.Printf("edge-host ready: epoch=%d http=%s udp=%s db=%s cas=%s", ldg.HostEpoch(), *listen, safety.Addr(), *dbPath, *casDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
