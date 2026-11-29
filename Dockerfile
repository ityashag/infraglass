# syntax=docker/dockerfile:1
# Infraglass container image: a static binary on distroless, running as a non-root user.
#
#   docker run --rm -p 127.0.0.1:7788:7788 ghcr.io/ityashag/infraglass            # the demo
#   docker run --rm -p 127.0.0.1:7788:7788 -v "$PWD:/work:ro" \
#     ghcr.io/ityashag/infraglass serve --state /work/state.json                  # your state
#
# The image has no Terraform: give it JSON from `terraform show -json` (and a runs directory for
# live applies). Base images are pinned by digest; Dependabot keeps them current.

FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" \
      -o /out/infraglass ./cmd/infraglass

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
LABEL org.opencontainers.image.title="Infraglass" \
      org.opencontainers.image.description="See what Terraform built, as one live picture" \
      org.opencontainers.image.source="https://github.com/ityashag/infraglass" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/infraglass /usr/local/bin/infraglass
# Inside a container the viewer has to listen on all interfaces to be reachable; publish the
# port to this machine only (-p 127.0.0.1:7788:7788). The session token still guards it.
ENV INFRAGLASS_ADDR=0.0.0.0 \
    INFRAGLASS_ALLOW_REMOTE=true \
    INFRAGLASS_NO_OPEN=true
WORKDIR /work
EXPOSE 7788
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s CMD ["/usr/local/bin/infraglass", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/infraglass"]
CMD ["demo"]
