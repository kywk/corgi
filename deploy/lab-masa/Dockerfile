FROM golang:1.23.12-bookworm AS go-build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -mod=readonly -ldflags="-s -w" -o /out/corgi ./cmd/gateway

FROM node:22.16.0-alpine AS ui-build
WORKDIR /ui
COPY ui/ .
COPY contracts/fixtures/ /contracts/fixtures/
RUN npm ci --no-audit --no-fund && npm run build:ui && npm run build -w @agent-gateway/admin

FROM alpine:3.22
RUN apk add --no-cache ca-certificates
COPY --from=go-build /out/corgi /app/corgi
COPY --from=ui-build /ui/admin/dist /app/ui
USER 65532:65532
ENV GATEWAY_ADDR=:8080 GATEWAY_ADMIN_DIR=/app/ui
ENTRYPOINT ["/app/corgi"]
