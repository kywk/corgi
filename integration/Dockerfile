FROM golang:1.23.12-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY internal/ internal/
COPY cmd/consumer-key-idle-report/ cmd/consumer-key-idle-report/
COPY cmd/node/ cmd/node/
COPY runtime/ runtime/
COPY cmd/worker-mcp/ cmd/worker-mcp/
COPY examples/event-receiver/ examples/event-receiver/
COPY integration/ integration/
RUN CGO_ENABLED=0 go build -trimpath -mod=readonly -o /out/ \
      ./integration/cmd/gateway-fixture ./cmd/consumer-key-idle-report ./cmd/node ./cmd/worker-mcp \
    && CGO_ENABLED=0 go test -mod=readonly -c -o /out/acceptance ./integration

FROM debian:bookworm-slim
COPY --from=build /out/ /usr/local/bin/
