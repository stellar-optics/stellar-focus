# syntax=docker/dockerfile:1

# Build stage: compile a static focus binary.
FROM --platform=$BUILDPLATFORM golang:1.25 AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags "-s -w -X github.com/stellar-optics/stellar-focus/internal/cli.Version=${VERSION}" \
    -o /out/focus ./cmd/focus

# Runtime stage: distroless static image with no shell or package manager,
# running as the non-root user.
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/focus /usr/local/bin/focus
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/focus"]
