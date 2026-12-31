package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/server"
	"github.com/specgate/specgate/services/verifier/internal/store"
	"github.com/specgate/specgate/services/verifier/internal/verifier"
	"github.com/specgate/specgate/shared/go/config"
)

const (
	defaultHTTPPort   = "8081"
	defaultGRPCPort   = "9081"
	dbConnectTimeout  = 10 * time.Second
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 15 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	if err := config.LoadDotEnv(".env"); err != nil {
		log.Printf("dotenv load skipped: %v", err)
	}

	dbCfg, err := config.LoadDatabaseConfig()
	if err != nil {
		log.Printf("running without database persistence: %v", err)
	}

	connectCtx, cancelConnect := context.WithTimeout(context.Background(), dbConnectTimeout)
	dbStore, err := store.Open(connectCtx, dbCfg)
	cancelConnect()
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		if err := dbStore.Close(); err != nil {
			log.Printf("database close failed: %v", err)
		}
	}()

	workerCount := parsePositiveInt("VERIFIER_WORKERS")
	queueSize := parsePositiveInt("VERIFIER_QUEUE_SIZE")
	pool := verifier.NewPool(workerCount, queueSize)

	httpPort := envOrDefault("VERIFIER_PORT", defaultHTTPPort)
	grpcPort := envOrDefault("VERIFIER_GRPC_PORT", defaultGRPCPort)

	httpServer := &http.Server{
		Addr:              ":" + httpPort,
		Handler:           server.NewHandler(pool, dbStore),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
	}

	grpcListener, err := net.Listen("tcp", ":"+grpcPort)
	if err != nil {
		log.Fatalf("grpc listen failed on :%s: %v", grpcPort, err)
	}
	grpcServer := server.NewGRPCServer(pool, dbStore)

	go func() {
		log.Printf("verifier HTTP listening on :%s", httpPort)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("http server failed: %v", err)
		}
	}()

	go func() {
		log.Printf("verifier gRPC listening on :%s", grpcPort)
		if err := grpcServer.Serve(grpcListener); err != nil {
			log.Printf("grpc server failed: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("http shutdown failed: %v", err)
	}
	grpcServer.GracefulStop()
	pool.Shutdown()
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func parsePositiveInt(envKey string) int {
	parsed, err := strconv.Atoi(os.Getenv(envKey))
	if err != nil || parsed < 1 {
		return 0
	}
	return parsed
}
