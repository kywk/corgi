FROM golang:1.23.12-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY gateway.go ./
COPY cmd/gateway/ cmd/gateway/
COPY internal/gateway/ internal/gateway/
COPY integration/baseline/*.go integration/baseline/
RUN CGO_ENABLED=0 go build -trimpath -mod=readonly -o /out/ ./cmd/gateway ./integration/baseline

FROM scratch
COPY --from=build /out/ /
USER 65532:65532
