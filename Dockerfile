# Every base is pinned by digest; Dependabot moves the tag and digest together.
# `make go-version-check` ties the golang tag to go.mod's toolchain.
# The web app, which the Go build embeds.
FROM --platform=$BUILDPLATFORM node:22-trixie-slim@sha256:6f138b2427f117f27aa0fedc7bc6bec5b8f028607358adb015545218ba75e15e AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26.11-trixie@sha256:9d04cecbc3a5e9781700b86e19d52cb120f13a4bd201f5efb35de29e4c25ba1d AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY --from=web /src/internal/webui/dist internal/webui/dist
ARG TARGETOS TARGETARCH
ARG VERSION=dev
ARG COMMIT=unknown
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-w -s -X github.com/vavallee/tallyfin/internal/version.version=$VERSION -X github.com/vavallee/tallyfin/internal/version.commit=$COMMIT" \
    -o /out/tallyfin ./cmd/tallyfin
# The data directory, writable by whatever user the container is given: a new
# named volume takes its mode from the image.
RUN install -d -m 1777 /out/root/var/lib/tallyfin

FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
LABEL org.opencontainers.image.title="Tallyfin" \
      org.opencontainers.image.description="Playback statistics, history and notifications for Jellyfin" \
      org.opencontainers.image.licenses="GPL-3.0-only" \
      org.opencontainers.image.source="https://github.com/vavallee/tallyfin"
COPY --from=build /out/root/ /
COPY --from=build /out/tallyfin /tallyfin
# By number, so a runtime that must see a non-root user can.
USER 65532:65532
VOLUME ["/var/lib/tallyfin"]
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=10s --start-period=30s --retries=3 CMD ["/tallyfin", "healthcheck"]
ENTRYPOINT ["/tallyfin"]
CMD ["serve"]
