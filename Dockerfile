FROM golang:1.27.5-trixie AS go-build
WORKDIR /src
ENV CGO_ENABLED=0 GOWORK=off
COPY go.mod go.sum ./
COPY sdks/go/go.mod ./sdks/go/
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY sdks/go/ ./sdks/go/
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY db/ ./db/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    go build -mod=readonly -trimpath -buildvcs=false -o /out/ \
      ./cmd/corgi-gateway ./cmd/corgi ./cmd/corgi-bridge

FROM node:24-alpine AS ui-build
WORKDIR /src/ui
COPY ui/package.json ui/package-lock.json ./
COPY ui/packages/design-system/package.json ./packages/design-system/
COPY ui/admin/package.json ./admin/
COPY ui/starter/package.json ./starter/
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY ui/tsconfig.base.json ./
COPY ui/packages/design-system/tsconfig.json ui/packages/design-system/styles.css ./packages/design-system/
COPY ui/packages/design-system/src/ ./packages/design-system/src/
COPY ui/admin/index.html ui/admin/tsconfig.json ui/admin/vite.config.ts ./admin/
COPY ui/admin/scripts/precompress.ts ui/admin/scripts/locale-chunks.ts ./admin/scripts/
COPY ui/admin/locales/ ./admin/locales/
COPY ui/admin/src/ ./admin/src/
COPY ui/admin/public/ ./admin/public/
RUN npm run build:ui && npm run build -w @agent-gateway/admin

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl openssl \
    && rm -rf /var/lib/apt/lists/*
COPY LICENSE NOTICE /usr/share/doc/corgi/
COPY --from=go-build /out/ /usr/local/bin/
COPY --from=ui-build /src/ui/admin/dist/ /app/admin/
ENV GATEWAY_ADMIN_DIR=/app/admin GATEWAY_LISTEN=:8080
WORKDIR /app
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/corgi-gateway"]
# GATEWAY_MODE selects the role, so the image sets no default argument.
