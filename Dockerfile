FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
COPY packages /src/packages
RUN npm ci --no-audit --no-fund
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM node:26-alpine AS collab
WORKDIR /src/collab
COPY collab/package.json collab/package-lock.json ./
COPY packages /src/packages
RUN npm ci --no-audit --no-fund
COPY collab ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist web/dist
# e2e/run.sh adds the tag devkeys, which accepts test licenses. Never publish such an image.
ARG TARGETOS TARGETARCH VERSION=0.1.0 GO_TAGS=ee
RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags "$GO_TAGS" \
    -ldflags "-s -w -X github.com/Moccilabs/pacetion/internal/platform/version.Version=$VERSION" \
    -o /out/pacetion ./cmd/pacetion

# The same Node.js for the platform of the image.
FROM node:26-alpine AS node

FROM alpine:3.23
# The client programs dump and restore the database for backups. They need the major
# version of the server in compose.yaml. A new volume takes the owner of its folder.
RUN apk add --no-cache ca-certificates tzdata postgresql18-client \
    && adduser -D -H -u 10001 pacetion \
    && install -d -o pacetion -g pacetion -m 0700 /var/lib/pacetion /run/pacetion
COPY --from=build /out/pacetion /usr/local/bin/pacetion
# Node.js runs the collab service. musl looks for libraries in /usr/local/lib, too.
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/lib/libstdc++.so.6 /usr/lib/libgcc_s.so.1 /usr/lib/libatomic.so.1 /usr/local/lib/
COPY --from=collab /src/collab/dist/collab.mjs /usr/local/lib/pacetion/collab.mjs
# The image contains the core (AGPL-3.0) and the paid features (commercial license).
COPY LICENSE /licenses/LICENSE
COPY ee/LICENSE /licenses/ee/LICENSE
COPY --from=collab /src/collab/dist/licenses.md /licenses/collab/licenses.md
USER pacetion
EXPOSE 8080
ENTRYPOINT ["pacetion"]
CMD ["serve"]
