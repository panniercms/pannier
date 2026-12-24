# syntax=docker/dockerfile:1

# ghcr.io/panniercms/pannier: a demo site for trying Pannier without Go
# (ADR 0057). It is the Studio starter's own image, SITE, with try.sh in
# front. scripts/try-image.sh builds both. A site of your own is not made from
# this image: it has its own Dockerfile (docs/deploy.md).

ARG SITE
FROM ${SITE}
COPY --chmod=755 try.sh /usr/local/bin/try
# On your own computer emails are written to the log, not sent.
ENV APP_ENV=local \
    APP_URL=http://localhost:8000
LABEL org.opencontainers.image.source="https://github.com/panniercms/pannier" \
    org.opencontainers.image.description="A demo site for trying Pannier, an open-source CMS" \
    org.opencontainers.image.licenses="Apache-2.0"
ENTRYPOINT ["try"]
