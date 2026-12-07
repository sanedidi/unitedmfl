# ---- build ----
FROM golang:1.24-alpine AS build
WORKDIR /src
# dependencies are vendored: the build needs no module proxy access
COPY . .
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/api ./cmd/api

# ---- runtime: poppler (PDF text layer) + tesseract (scanned protocols / photos)
#      + libvips (match photo reports → WebP, HEIC from iPhones via vips-heif) ----
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata poppler-utils tesseract-ocr tesseract-ocr-data-eng vips-tools vips-heif \
 && addgroup -S app && adduser -S app -G app \
 && mkdir -p /data/uploads && chown -R app:app /data
ENV TZ=Asia/Tashkent UPLOAD_DIR=/data/uploads ADDR=:8080
COPY --from=build /out/api /usr/local/bin/api
# shown on the dashboard («Oxirgi deploy»); set by deploy/deploy.sh
ARG GIT_COMMIT=""
ARG BUILT_AT=""
ENV APP_COMMIT=$GIT_COMMIT APP_BUILT_AT=$BUILT_AT
USER app
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/usr/local/bin/api"]
