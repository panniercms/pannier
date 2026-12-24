# syntax=docker/dockerfile:1

# The reference application (app/) as a static binary on a distroless base,
# for compose.yaml and CI. Build it with `docker build -t pannier .` A site's
# own image is the Dockerfile every starter has (docs/deploy.md).
#
# Data lives in /data: the SQLite database (unless DATABASE_URL points at
# PostgreSQL) and the encryption key, created on first start.

FROM node:24-alpine AS admin
WORKDIR /src/admin
COPY admin/package.json admin/package-lock.json ./
RUN npm ci
COPY admin/ ./
RUN npm run build

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY app/go.mod app/go.sum ./app/
RUN cd app && go mod download
COPY . .
COPY --from=admin /src/admin/dist ./admin/dist
RUN cd app && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/pannier . \
    && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/pannier /usr/local/bin/pannier
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV APP_ENV=production \
    APP_BASE_PATH=/data \
    APP_CIPHER=aes-256-gcm \
    PANNIER_KEY_FILE=/data/app.key \
    DATABASE_URL=sqlite:///data/pannier.sqlite \
    SERVER_HOST=0.0.0.0 \
    SERVER_PORT=8000 \
    SESSION_DRIVER=cookie \
    CACHE_STORE=memory \
    QUEUE_CONNECTION=sync \
    LOG_CHANNEL=stderr \
    OTEL_SDK_DISABLED=true
VOLUME /data
EXPOSE 8000
USER nonroot
ENTRYPOINT ["pannier"]
