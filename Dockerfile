# syntax=docker/dockerfile:1

# The build stage runs on the machine's own platform and cross-compiles for the
# target, so a multi-platform build needs no emulation for Go.
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build

WORKDIR /src

# Cache module downloads separately from source.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown
ARG TARGETOS=linux
ARG TARGETARCH

RUN mkdir -p /out/state

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
      -ldflags "-s -w \
        -X github.com/sasho132/drydock/internal/version.Version=${VERSION} \
        -X github.com/sasho132/drydock/internal/version.Commit=${COMMIT} \
        -X github.com/sasho132/drydock/internal/version.Date=${DATE}" \
      -o /out/drydock .

# distroless/static ships CA certificates (needed for HTTPS registries) and a
# nonroot user, with no shell or package manager.
FROM gcr.io/distroless/static-debian12:nonroot

# GitHub links the published package to this repository through the source
# label, and shows the description and licence on the package page. make
# release adds the same values as index annotations, which is where GitHub
# reads them for a multi-platform image; keep the two in step.
LABEL org.opencontainers.image.source="https://github.com/sasho132/drydock" \
      org.opencontainers.image.description="Docker auto-updater that verifies each update and rolls back the ones that fail." \
      org.opencontainers.image.licenses="MIT"

COPY --from=build /out/drydock /drydock

# Create the state directory owned by the runtime user. A fresh named volume
# mounted here inherits this ownership, so the nonroot user can write to it.
COPY --from=build --chown=65532:65532 /out/state /var/lib/drydock

ENV DRYDOCK_STATE_FILE=/var/lib/drydock/state.json
# Lets os.UserHomeDir() find ~/.docker/config.json if it is mounted.
ENV HOME=/home/nonroot

# History and rollback snapshots live here. Mount a volume.
VOLUME ["/var/lib/drydock"]

USER nonroot:nonroot
EXPOSE 8080

ENTRYPOINT ["/drydock"]
CMD ["run"]
