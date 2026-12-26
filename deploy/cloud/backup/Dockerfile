# PostgreSQL that sends its write-ahead log to another provider, and the tools that make and restore
# backups. The database and the containers that back it up use the same image.
FROM postgres:18.7-alpine@sha256:8b91ad9fee480dd9c050dd82285299bd6922db2a7cf19afb00fdb936ec561ce5 AS base

# pgBackRest (MIT) has no official programs, so this builds its release. The digest covers all platforms.
FROM base AS pgbackrest
ARG PGBACKREST_VERSION=2.60.2 PGBACKREST_SHA256=eef41e7fdafb9259fcbc5ffe7353933b25fbf8ddcafff5ad6ad8d5d1281b3857
RUN apk add --no-cache build-base meson bzip2-dev curl-dev libxml2-dev lz4-dev openssl-dev zlib-dev zstd-dev
RUN wget -q -O /tmp/source.tar.gz "https://github.com/pgbackrest/pgbackrest/releases/download/release/$PGBACKREST_VERSION/pgbackrest-$PGBACKREST_VERSION.tar.gz" \
    && echo "$PGBACKREST_SHA256  /tmp/source.tar.gz" | sha256sum -c - \
    && mkdir /tmp/source && tar -xzf /tmp/source.tar.gz -C /tmp/source --strip-components=1 \
    && PKG_CONFIG_PATH=/usr/local/lib/pkgconfig meson setup --buildtype=release /tmp/build /tmp/source \
    && ninja -C /tmp/build \
    && install -D -s /tmp/build/src/pgbackrest /out/pgbackrest \
    && install -D -m 644 /tmp/source/LICENSE /out/licenses/pgbackrest

# rclone (MIT) copies the files that people upload.
FROM base AS rclone
ARG RCLONE_VERSION=1.76.1 TARGETARCH
RUN case "$TARGETARCH" in \
      amd64) digest=76e009a1d5d9325eeec3f9e0f6140c48f7b06a8cc66cec4d8ce8f1024ffa6c31 ;; \
      arm64) digest=3eef4b7ed3f71f9d8c37ab63939caafb35f61441819bb91c53b4ce5c1181c698 ;; \
      *) echo "there is no digest of rclone for $TARGETARCH" >&2; exit 1 ;; \
    esac \
    && wget -q -O /tmp/rclone.zip "https://downloads.rclone.org/v$RCLONE_VERSION/rclone-v$RCLONE_VERSION-linux-$TARGETARCH.zip" \
    && echo "$digest  /tmp/rclone.zip" | sha256sum -c - \
    && unzip -q -j /tmp/rclone.zip '*/rclone' -d /out && chmod 755 /out/rclone

FROM base
RUN apk add --no-cache ca-certificates jq libbz2 libxml2 tzdata \
    && install -d -o postgres -g postgres -m 0700 /var/spool/pgbackrest /var/lib/postgresql
COPY --from=pgbackrest /out/pgbackrest /usr/local/bin/pgbackrest
COPY --from=pgbackrest /out/licenses /licenses
COPY --from=rclone /out/rclone /usr/local/bin/rclone
COPY pacetion-backup.sh /usr/local/bin/pacetion-backup
