# Multi-stage server image. The client CLI is released separately.
FROM node:20-alpine AS node-builder
WORKDIR /src
COPY web/front/package.json web/front/package-lock.json web/front/
COPY web/admin/package.json web/admin/package-lock.json web/admin/
RUN cd web/front && npm ci
RUN cd web/admin && npm ci
COPY . .
RUN cd web/front && npm run build
RUN cd web/admin && npm run build

# The server uses SQLite through CGO. Client builds never use this stage.
FROM golang:1.25-alpine AS go-builder
RUN apk add --no-cache build-base sqlite-dev
ENV CGO_ENABLED=1
WORKDIR /src
COPY . .
COPY --from=node-builder /src/internal/web/dist /src/internal/web/dist
ARG VERSION=dev
ARG COMMIT=none
RUN go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" -o /out/fenfa-server ./cmd/server

FROM alpine:3.24 AS signing-tools
RUN apk add --no-cache ca-certificates build-base openssl-dev pkgconf
WORKDIR /tools
RUN set -eu; \
    case "$(apk --print-arch)" in \
      aarch64) rc_arch=aarch64; rc_hash=4af92c87ddf52f5f2d1258a3b4e56c7dcb8f1b2468df744976c5f139e031961f ;; \
      x86_64) rc_arch=x86_64; rc_hash=dbe85cedd8ee4217b64e9a0e4c2aef92ab8bcaaa41f20bde99781ff02e600002 ;; \
      *) exit 1 ;; \
    esac; \
    rc_archive="apple-codesign-0.29.0-${rc_arch}-unknown-linux-musl"; \
    wget -q "https://github.com/indygreg/apple-platform-rs/releases/download/apple-codesign/0.29.0/${rc_archive}.tar.gz"; \
    echo "${rc_hash}  ${rc_archive}.tar.gz" | sha256sum -c; \
    tar -xzf "${rc_archive}.tar.gz" --strip-components=1 "${rc_archive}/rcodesign"; \
    wget -q -O zsign.tar.gz https://codeload.github.com/zhlynn/zsign/tar.gz/refs/tags/v1.1.3; \
    echo 'a18493f399208dde3293efd753642cdda05e0506c3b05270ad6eb893d0a061af  zsign.tar.gz' | sha256sum -c; \
    tar -xzf zsign.tar.gz; \
    make -j 4 -C zsign-1.1.3/build/linux VERSION=1.1.3 CXX="g++ -include ctime"; \
    mv zsign-1.1.3/bin/zsign .; \
    wget -q -O android-build.zip https://dl.google.com/android/repository/build-tools_r36_linux.zip; \
    echo '5d9ac77fb6ff43d9da518a337b4fcf8f9097113df531d99ccefe80ef7ce8250b  android-build.zip' | sha256sum -c; \
    unzip -p android-build.zip android-16/lib/apksigner.jar > apksigner.jar

FROM alpine:3.24
RUN apk add --no-cache ca-certificates sqlite-libs tzdata su-exec 7zip icoutils openssl openjdk21-jre-headless \
    && adduser -D -H -u 10001 appuser
WORKDIR /app
COPY --from=go-builder /out/fenfa-server /app/fenfa-server
COPY --from=signing-tools /tools/rcodesign /tools/zsign /usr/local/bin/
COPY --from=signing-tools /tools/apksigner.jar /opt/fenfa-signing/apksigner.jar
COPY scripts/entrypoint.sh /app/entrypoint.sh
RUN chmod +x /app/entrypoint.sh
VOLUME ["/data", "/app/uploads"]
ENV FENFA_DATA_DIR=/data
EXPOSE 8000
ENTRYPOINT ["/app/entrypoint.sh"]
# cmd/server starts the HTTP service with no subcommand.
CMD []
