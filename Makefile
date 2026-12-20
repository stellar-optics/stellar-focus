test:
	go test -v -race ./...

test-props:
	go test ./pkg/focus -run 'TestProperty' -count=1 -v

bench:
	go test -run '^$$' -bench . -benchmem -count 6 ./pkg/...

lint:
	golangci-lint run

fmt:
	go fmt ./...

build:
	go build ./...
