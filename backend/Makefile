DB ?= postgres://provost:provost@localhost:5432/provost_test?sslmode=disable

.PHONY: build test test-unit run migrate bootstrap loadtest spec-check sdk
build:
	go build -o bin/provost ./cmd/provost

test-unit:
	go test ./internal/ticket ./internal/sla

# Integration tests need a dedicated database; do not run a server against it
# at the same time (its workers would compete for the tests' jobs).
test:
	PROVOST_TEST_DATABASE_URL='$(DB)' go test -race -count=1 ./...

run:
	PROVOST_DATABASE_URL='$(DB)' go run ./cmd/provost serve

migrate:
	PROVOST_DATABASE_URL='$(DB)' go run ./cmd/provost migrate

bootstrap:
	PROVOST_DATABASE_URL='$(DB)' go run ./cmd/provost bootstrap --email $(EMAIL)

loadtest:
	go run ./cmd/loadtest -c 64 -d 15s

# Validate the OpenAPI contract (needs: pip install openapi-spec-validator pyyaml).
spec-check:
	python3 -c "import yaml; from openapi_spec_validator import validate; validate(yaml.safe_load(open('internal/api/openapi.yaml')))" && echo spec valid

# Generate client SDKs from the contract with a pinned generator (needs Docker).
# Output lands in sdk/generated/ (git-ignored); see sdk/README.md for what it does and does not give you.
GEN = openapitools/openapi-generator-cli:v7.10.0
sdk: spec-check
	for lang in python typescript-fetch go; do \
	  docker run --rm -v "$$PWD:/w" $(GEN) generate -i /w/internal/api/openapi.yaml -g $$lang \
	    -o /w/sdk/generated/$$lang --additional-properties=packageName=provost,projectName=provost-client ; \
	done
