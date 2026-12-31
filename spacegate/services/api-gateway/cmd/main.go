package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/specgate/specgate/services/api-gateway/internal/clients"
	"github.com/specgate/specgate/services/api-gateway/internal/config"
	"github.com/specgate/specgate/services/api-gateway/internal/routes"
	sharedcfg "github.com/specgate/specgate/shared/go/config"
)

const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 15 * time.Second
	shutdownTimeout   = 10 * time.Second
)

func main() {
	if err := sharedcfg.LoadDotEnv(".env"); err != nil {
		log.Printf("dotenv load skipped: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}

	var grpcClients *clients.GRPCClients
	if cfg.IdentityGRPCAddr != "" || cfg.VerifierGRPCAddr != "" {
		grpcClients, err = clients.DialGRPC(cfg.IdentityGRPCAddr, cfg.VerifierGRPCAddr)
		if err != nil {
			log.Fatalf("grpc client setup failed: %v", err)
		}
		defer func() {
			if err := grpcClients.Close(); err != nil {
				log.Printf("grpc close failed: %v", err)
			}
		}()
	}

	httpServer := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           routes.NewRouterWithClients(cfg, grpcClients),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
	}

	go func() {
		log.Printf("api-gateway listening on :%s", cfg.Port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("api-gateway failed: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("http shutdown failed: %v", err)
	}
}
