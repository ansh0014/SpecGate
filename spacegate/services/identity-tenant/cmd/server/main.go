package main

import (
	"context"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	grpcserver "github.com/specgate/specgate/services/identity-tenant/internal/grpc"
	"github.com/specgate/specgate/services/identity-tenant/internal/jwt"
	"github.com/specgate/specgate/services/identity-tenant/internal/repo"
	"github.com/specgate/specgate/shared/go/config"
)

const (
	defaultGRPCPort  = "9083"
	dbConnectTimeout = 10 * time.Second
	defaultTokenTTL  = 15 * time.Minute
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
	store, err := repo.Open(connectCtx, dbCfg)
	cancelConnect()
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		if err := store.Close(); err != nil {
			log.Printf("database close failed: %v", err)
		}
	}()

	signer, err := jwt.NewSigner(os.Getenv("IDENTITY_SIGNING_KEY_HEX"))
	if err != nil {
		log.Fatal(err)
	}

	grpcPort := os.Getenv("IDENTITY_GRPC_PORT")
	if grpcPort == "" {
		grpcPort = defaultGRPCPort
	}

	lis, err := net.Listen("tcp", ":"+grpcPort)
	if err != nil {
		log.Fatalf("identity-tenant listen failed on :%s: %v", grpcPort, err)
	}

	srv := grpcserver.NewServer(store, signer, defaultTokenTTL)
	go func() {
		log.Printf("identity-tenant gRPC listening on :%s", grpcPort)
		if err := srv.Serve(lis); err != nil {
			log.Printf("grpc server failed: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	srv.GracefulStop()
}
