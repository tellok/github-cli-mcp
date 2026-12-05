FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS metadata
ARG GH_VERSION
RUN apk add --no-cache ca-certificates git python3 py3-yaml
RUN set -eu; printf '%s' "$GH_VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; \
    git clone --quiet --depth 1 --branch "v$GH_VERSION" https://github.com/cli/cli /upstream
COPY scripts/bundle-skills.py /bundle-skills.py
RUN python3 /bundle-skills.py /upstream/skills > /bundled-skills.json
WORKDIR /upstream
COPY scripts/export-gh-catalog.go.in ./cmd/gen-docs/mcp_catalog.go
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOWORK=off CGO_ENABLED=0 GH_MCP_EXPORT_CATALOG=1 go run -mod=readonly ./cmd/gen-docs > /catalog.json \
    && test -s /catalog.json

FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS adapter
ARG TARGETOS
ARG TARGETARCH
ARG GH_VERSION
WORKDIR /src
COPY go.mod *.go ./
COPY --from=metadata /bundled-skills.json ./bundled-skills.json
RUN CGO_ENABLED=0 go test ./... && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=$GH_VERSION" -o /mcp .

FROM --platform=$BUILDPLATFORM alpine:3.22 AS upstream
ARG TARGETARCH
ARG GH_VERSION
RUN apk add --no-cache ca-certificates curl
RUN set -eu; case "$TARGETARCH" in amd64|arm64) ;; *) exit 1;; esac; \
    printf '%s' "$GH_VERSION" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; \
    dir="gh_${GH_VERSION}_linux_${TARGETARCH}"; file="$dir.tar.gz"; \
    root="https://github.com/cli/cli/releases/download/v${GH_VERSION}"; \
    curl -fsSL --retry 3 "$root/$file" -o "$file"; \
    curl -fsSL --retry 3 "$root/gh_${GH_VERSION}_checksums.txt" -o sums; \
    awk -v f="$file" '$2==f { print }' sums > wanted; test "$(wc -l < wanted)" -eq 1; sha256sum -c wanted; \
    tar -xzf "$file" "$dir/bin/gh" "$dir/LICENSE"; cp "$dir/bin/gh" /gh; cp "$dir/LICENSE" /GH-LICENSE; \
    chmod 0755 /gh

FROM alpine:3.22
RUN apk add --no-cache git openssh-client ca-certificates bash     && addgroup -S -g 65532 ghmcp \
    && adduser -S -D -H -u 65532 -G ghmcp -h /workspace ghmcp \
    && mkdir -p /workspace && chown 65532:65532 /workspace
ARG GH_VERSION
LABEL org.opencontainers.image.source="https://github.com/tellok/github-cli-mcp" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version=$GH_VERSION
COPY --from=adapter /mcp /usr/local/bin/github-cli-mcp
COPY --from=upstream /gh /usr/local/bin/gh
COPY --from=metadata /catalog.json /usr/local/share/github-cli-mcp/catalog.json
COPY --from=upstream /GH-LICENSE /licenses/github-cli.txt
COPY LICENSE /licenses/adapter.txt
WORKDIR /workspace
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/github-cli-mcp"]
