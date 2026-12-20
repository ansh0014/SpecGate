.PHONY: dev down migrate test build deploy

dev:
	docker compose -f deploy/dev.yml up --build

down:
	docker compose -f deploy/dev.yml down

migrate:
	bash deploy/scripts/migrate.sh

test:
	cd gateway && go test -v ./...
	cd services/verifier && go test -v ./...
	cd services/compiler && python -m unittest discover -s tests -v

build:
	cd gateway && go build ./...
	cd services/verifier && go build ./...

deploy:
	bash deploy/scripts/deploy.sh
