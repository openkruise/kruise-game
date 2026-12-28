# Build the manager binary
FROM golang:1.26.12-alpine3.24 AS builder
ARG LDFLAGS=" -s -w"

WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the go source
COPY main.go main.go
COPY apis/ apis/
COPY pkg/ pkg/
COPY cloudprovider/ cloudprovider/

# Build
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -a -ldflags "${LDFLAGS}" -o manager main.go

# Package the manager binary in a supported Alpine image.
FROM alpine:3.24
RUN apk upgrade --no-cache && apk add --no-cache ca-certificates && update-ca-certificates
WORKDIR /
COPY --from=builder /workspace/manager .

ENTRYPOINT ["/manager"]
