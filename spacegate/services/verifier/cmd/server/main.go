package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/specgate/specgate/services/verifier/internal/config"
	"github.com/specgate/specgate/services/verifier/internal/repo"
	"github.com/specgate/specgate/services/verifier/internal/routes"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	store, err := repo.Open(ctx, config.DatabaseURL())
	cancel()
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	server := &http.Server{Addr: ":" + config.Port(), Handler: routes.NewRouter(store), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("server failed: %v", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdown, done := context.WithTimeout(context.Background(), 10*time.Second)
	defer done()
	if err := server.Shutdown(shutdown); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
