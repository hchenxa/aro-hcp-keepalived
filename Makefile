BINARY_NAME=aro-hcp-keepalived
IMAGE_NAME=aro-hcp-keepalived
IMAGE_TAG=latest

.PHONY: build run clean test docker-build

build:
	go build -o $(BINARY_NAME) .

run: build
	./$(BINARY_NAME)

clean:
	rm -f $(BINARY_NAME)

test:
	go test ./...

docker-build:
	docker build -t $(IMAGE_NAME):$(IMAGE_TAG) .

tidy:
	go mod tidy
