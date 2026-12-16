FROM golang:1.27.5-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY sdks/go/go.mod sdks/go/go.sum ./sdks/go/
RUN go mod download
COPY sdks/go/ ./sdks/go/
COPY cmd/corgi/ cmd/corgi/
COPY db/ db/
COPY internal/ internal/
COPY runtime/ runtime/
COPY cmd/consumer-key-idle-report/ cmd/consumer-key-idle-report/
COPY cmd/node/ cmd/node/
COPY cmd/worker-mcp/ cmd/worker-mcp/
COPY contracts/fixtures/ contracts/fixtures/
COPY docs/requirements/customer-assistant-consumer/spec.md docs/requirements/customer-assistant-consumer/spec.md
COPY examples/customer-assistant/ examples/customer-assistant/
COPY examples/consumer-costs/ examples/consumer-costs/
COPY examples/embedded/ examples/embedded/
COPY examples/event-receiver/ examples/event-receiver/
COPY integration/ integration/
RUN CGO_ENABLED=0 go build -trimpath -mod=readonly -o /out/ \
      ./cmd/corgi ./cmd/consumer-key-idle-report ./cmd/node ./cmd/worker-mcp \
    && CGO_ENABLED=0 go test -mod=readonly -c -o /out/acceptance ./integration

FROM debian:bookworm-slim
COPY --from=build /out/ /usr/local/bin/
COPY --from=build /src/integration/testdata/ /fixtures/integration/testdata/
COPY --from=build /src/contracts/fixtures/ /fixtures/contracts/fixtures/
COPY --from=build /src/docs/ /fixtures/docs/
COPY --from=build /src/examples/ /fixtures/examples/
