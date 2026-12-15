# The gateway's container image: a static Go binary on a distroless base.
#
#   build:   golang, on the build machine's own architecture, cross-compiling
#            for the target (arm64 for Fargate on Graviton)
#   runtime: distroless/static, nonroot: no shell, no package manager,
#            nothing but the binary, CA certificates and time zone data

FROM --platform=$BUILDPLATFORM golang:1.27.5-trixie AS build
ARG TARGETOS TARGETARCH
WORKDIR /src

# Dependencies first, so editing code doesn't re-download modules.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/gateway ./cmd/gateway

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/gateway /gateway
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/gateway"]
