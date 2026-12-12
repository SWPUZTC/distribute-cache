.PHONY: test run

test:
	go test -count=1 -v ./...

run:
	go run ./cmd/server/main.go
