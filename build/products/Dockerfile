FROM golang:1.26-alpine AS build

WORKDIR /app/src

ENV CGO_ENABLED=0 \
    GOOS=linux \
    GOCACHE=/root/.cache/go-build \
    GOMODCACHE=/root/go/pkg/mod

# Leverage build cache by copying go.mod and go.sum first
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/go/pkg/mod go mod download && go mod verify

COPY . .

ARG VERSION=dev
RUN --mount=type=cache,target=/root/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -ldflags "-s -w -X main.version=${VERSION}" -o /app/products ./cmd/products

FROM alpine:3.22 AS app

# curl for health checks
RUN apk --update --no-cache add curl

ARG user=app
ARG group=app
RUN addgroup -S $group && adduser -S -G $group -H -D $user

COPY --chown=$user:$group --from=build /app/products /usr/local/bin/products

USER $user

EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=5s --start-period=20s --retries=3 CMD curl --fail http://localhost:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/products"]
