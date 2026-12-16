VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
CROSS_ARCHES ?= amd64 arm64
DIST ?= dist

.PHONY: build cross cross-windows test dist dist-checksums clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/spotlane ./cmd/spotlane

cross: $(addprefix cross-,$(CROSS_ARCHES))

cross-%:
	CGO_ENABLED=0 GOOS=linux GOARCH=$* go build -trimpath -ldflags '$(LDFLAGS)' -o bin/spotlane-linux-$* ./cmd/spotlane

cross-windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags '$(LDFLAGS)' -o bin/spotlane-windows-amd64.exe ./cmd/spotlane

test:
	go vet ./...
	go test ./...

dist:
	rm -rf '$(DIST)'
	scripts/dist.sh build '$(VERSION)' '$(DIST)'
	scripts/dist.sh checksums '$(DIST)'

dist-checksums:
	scripts/dist.sh checksums '$(DIST)'

clean:
	rm -rf bin dist
