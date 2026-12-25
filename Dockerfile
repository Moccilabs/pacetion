FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist web/dist
ARG TARGETOS TARGETARCH VERSION=0.1.0
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags ee \
    -ldflags "-s -w -X github.com/Moccilabs/pacetion/internal/platform/version.Version=$VERSION" \
    -o /out/pacetion ./cmd/pacetion

FROM alpine:3.23
RUN apk add --no-cache ca-certificates tzdata && adduser -D -H -u 10001 pacetion
COPY --from=build /out/pacetion /usr/local/bin/pacetion
# The image contains the core (AGPL-3.0) and the paid features (commercial license).
COPY LICENSE /licenses/LICENSE
COPY ee/LICENSE /licenses/ee/LICENSE
USER pacetion
EXPOSE 8080
ENTRYPOINT ["pacetion"]
CMD ["serve"]
