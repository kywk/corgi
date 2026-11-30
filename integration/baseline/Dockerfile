FROM golang:1.23.12-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY gateway.go ./
COPY cmd/gateway/ cmd/gateway/
COPY internal/gateway/ internal/gateway/
COPY integration/baseline/*.go integration/baseline/
RUN CGO_ENABLED=0 go build -trimpath -mod=readonly -o /out/ ./cmd/gateway ./integration/baseline

FROM scratch AS baseline
COPY --from=build /out/ /
USER 65532:65532

FROM golang:1.23.12-bookworm AS legacy
WORKDIR /src
COPY --from=legacy-source go.mod go.sum ./
RUN go mod download
COPY --from=legacy-source gateway.go ./
COPY --from=legacy-source cmd/gateway/ cmd/gateway/
COPY --from=legacy-source internal/gateway/ internal/gateway/
COPY --from=legacy-source runtime/ runtime/
COPY integration/baseline/legacy-node/ integration/baseline/legacy-node/
RUN CGO_ENABLED=0 go build -trimpath -mod=readonly -o /out/ ./cmd/gateway ./integration/baseline/legacy-node

FROM scratch AS legacy-gateway
COPY --from=legacy /out/gateway /gateway
USER 65532:65532

FROM baseline AS rehearsal
COPY --from=legacy /out/legacy-node /legacy-node

FROM baseline AS default
