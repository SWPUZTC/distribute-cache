.PHONY: test run proto

PORTS := 8001 8002 8003

test:
	go test -count=1 -v ./...

# wait -n 返回 128 + 信号编号时，允许单独停掉一个节点，方便测试故障回退。
run: SHELL := /bin/bash
run:
	@set -e; \
	server=$$(mktemp); \
	trap 'kill $$(jobs -p) 2>/dev/null || true; wait; rm -f "$$server"' EXIT; \
	trap 'exit 0' INT TERM HUP; \
	go build -o "$$server" ./cmd/server; \
	for port in $(PORTS); do \
		addr="127.0.0.1:$$port"; \
		"$$server" -addr "$$addr" > >(sed -u "s/^/[$$port] /") 2>&1 & \
		echo "http://$$addr (PID $$!)"; \
	done; \
	for port in $(PORTS); do \
		wait -n || { status=$$?; (( status > 128 )) || exit "$$status"; }; \
	done

proto:
	protoc --go_out=. --go_opt=paths=source_relative \
		--go-grpc_out=. --go-grpc_opt=paths=source_relative \
		groupcachepb/groupcache.proto