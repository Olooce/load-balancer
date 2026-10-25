# Build from the repository root:
#   docker build -f deploy/Dockerfile -t load-balancer .
# The same Dockerfile builds the example servers via TARGET, e.g.
#   docker build -f deploy/Dockerfile --build-arg TARGET=./examples/server1 -t lb-server1 .
FROM golang:1.24-alpine AS build

ARG TARGET=./cmd/load-balancer

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app "$TARGET"

FROM alpine:3.20

WORKDIR /app
COPY --from=build /out/app /app/app
COPY configs /app/configs

RUN adduser -D -H app
USER app

EXPOSE 8080 9090
ENTRYPOINT ["/app/app"]
