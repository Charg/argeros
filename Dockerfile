# cmd/site in a distroless, non-root image. The build stage runs on the build machine, tests, and
# cross-compiles: the binary is pure Go (CGO_ENABLED=0), SQLite included.

# The golang tag follows go.mod's go line.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS build
ARG TARGETOS TARGETARCH
ENV CGO_ENABLED=0
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go test ./...
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/site ./cmd/site \
 && mkdir /out/data

# Non-root, no shell. HTTP on 8080 (behind Traefik), /healthz on 8081, the database in /data (the
# cluster mounts a volume there).
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build --chown=nonroot:nonroot /out/data /data
COPY --from=build /out/site /site
EXPOSE 8080 8081
ENTRYPOINT ["/site", "-data", "/data"]
