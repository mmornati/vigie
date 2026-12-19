# syntax=docker/dockerfile:1
# The build stage runs on the machine that builds and cross-compiles for the
# target: an image for another architecture needs no emulation.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:cf2fc05a29c7c40e7e14c6528ed5ca016d2b82daa1104c8004d9679589c7ed4d AS build
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
# Some hosts are refused by Google's module proxy (403). Fall back to a second proxy,
# then to the origins. go.sum pins every module's hash, so a proxy cannot alter the code,
# and GOFLAGS forbids adding entries that are not already pinned.
ARG GOPROXY="https://proxy.golang.org|https://goproxy.io|direct"
ENV GOPROXY=${GOPROXY} GOFLAGS=-mod=readonly
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY data ./data
COPY internal ./internal
COPY web/embed.go ./web/embed.go
COPY web/app ./web/app
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/vigie ./cmd/vigie
# Empty directory for the database volume, owned by the runtime user below.
RUN mkdir -p /out/data && chown 65532:65532 /out/data && chmod 700 /out/data

# Minimal user database for the unprivileged runtime user.
RUN printf 'nonroot:x:65532:65532:nonroot:/:/sbin/nologin\n' > /out/passwd && printf 'nonroot:x:65532:\n' > /out/group

# scratch: only the binary, CA certificates and time zones. No shell, no package manager,
# and no second registry to depend on at build time.
FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/local/go/lib/time/zoneinfo.zip /usr/local/go/lib/time/zoneinfo.zip
COPY --from=build /out/passwd /out/group /etc/
ENV ZONEINFO=/usr/local/go/lib/time/zoneinfo.zip
COPY --from=build /out/vigie /vigie
COPY --from=build --chown=65532:65532 /out/data /data
ENV VIGIE_DB_PATH=/data/vigie.db
VOLUME /data
USER 65532:65532
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 CMD ["/vigie", "healthcheck"]
ENTRYPOINT ["/vigie"]
CMD ["serve"]
