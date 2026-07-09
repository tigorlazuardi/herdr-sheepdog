.PHONY: build test verify fmt vet

build:
	CGO_ENABLED=0 go build ./...

test:
	CGO_ENABLED=0 go test ./...

verify: fmt vet test

fmt:
	@test -z "$(shell gofmt -l .)" || (gofmt -l . && exit 1)

vet:
	CGO_ENABLED=0 go vet ./...
