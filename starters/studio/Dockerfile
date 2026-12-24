# syntax=docker/dockerfile:1

# The site as one container, for any host that runs one. It keeps what changes
# (the SQLite database, uploads, backups) in /data: give that a volume.
#
#   docker build -t site .
#   docker run -d -p 8000:8000 -v site:/data -e APP_URL=http://localhost:8000 site
#
# docker/site.sh is what it runs. Pannier's guide to putting a site online:
# https://panniercms.com/guides/deploy

FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/site .

FROM alpine:3.23
# With PostgreSQL, add its tools for pannier:backup, at least as new as your
# server: postgresql18-client.
RUN apk add --no-cache su-exec tzdata && mkdir /data
COPY --from=build /out/site /app/site
COPY --chmod=755 docker/site.sh /usr/local/bin/site
COPY public /app/public
ENV APP_ENV=production \
    APP_DEBUG=false \
    APP_BASE_PATH=/data \
    DATABASE_URL=sqlite:///data/storage/site.sqlite \
    SERVER_HOST=0.0.0.0 \
    SESSION_DRIVER=cookie \
    CACHE_STORE=database \
    QUEUE_CONNECTION=database \
    MAIL_MAILER=pannier \
    LOG_CHANNEL=stderr \
    OTEL_SDK_DISABLED=true
WORKDIR /data
VOLUME /data
EXPOSE 8000
HEALTHCHECK --interval=30s --timeout=5s --start-period=60s --start-interval=2s \
    CMD wget -q -O /dev/null "http://127.0.0.1:${SERVER_PORT:-${PORT:-8000}}/up" || exit 1
ENTRYPOINT ["site"]
