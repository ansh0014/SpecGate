package main

import (
	"log"
	"net/http"
	"time"

	"github.com/specgate/specgate/services/api-gateway/internal/config"
	"github.com/specgate/specgate/services/api-gateway/internal/routes"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: ":" + cfg.Port, Handler: routes.NewRouter(cfg), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second}
	log.Fatal(server.ListenAndServe())
}
