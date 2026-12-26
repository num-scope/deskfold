APP := Deskfold
TARGET := build/darwin-$(shell go env GOARCH)/$(APP).app
export MACOSX_DEPLOYMENT_TARGET := 13.0
export CGO_ENABLED := 1
export CGO_CFLAGS := -O2 -g -mmacosx-version-min=13.0
export CGO_LDFLAGS := -O2 -g -mmacosx-version-min=13.0
export GOFLAGS := -buildvcs=false

.PHONY: build check run

build:
	go tool mygo build -skip-dmg
	codesign --verify --deep --strict "$(TARGET)"

check:
	go mod verify
	go test -race ./...
	go tool mygo vet

run:
	go run .
