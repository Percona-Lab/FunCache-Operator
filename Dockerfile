FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27 AS build
ARG TARGETOS TARGETARCH VERSION=0.1.0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY api api
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
  -ldflags "-s -w -X github.com/percona-lab/funcache-operator/internal/controller.Version=$VERSION" -o /manager ./cmd

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /manager /manager
COPY LICENSE /LICENSE
USER 65532:65532
ENTRYPOINT ["/manager"]
LABEL org.opencontainers.image.title="FunCache operator" \
      org.opencontainers.image.source="https://github.com/Percona-Lab/FunCache-Operator" \
      org.opencontainers.image.licenses="Apache-2.0"
