# syntax=docker/dockerfile:1
# The server alone: one static program and the certificates it checks others with.
FROM --platform=$BUILDPLATFORM golang:1-alpine AS build
ARG TARGETOS TARGETARCH VERSION=dev
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/delos-ps-server .
RUN cp /etc/ssl/certs/ca-certificates.crt /out/

FROM scratch
LABEL org.opencontainers.image.source=https://github.com/un4ckn0wl3z/delos-ps \
      org.opencontainers.image.description="Your own PS4 and PS5 packages, from your server to your console"
COPY --from=build /out/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/delos-ps-server /delos-ps-server
COPY server/THIRD_PARTY.txt /THIRD_PARTY.txt
ENV DELOSPS_DOCKER=1 DELOSPS_DATA=/data DELOSPS_ROOT=/games TMPDIR=/data
VOLUME /data
EXPOSE 26490
HEALTHCHECK --interval=1m --timeout=10s --start-period=30s CMD ["/delos-ps-server", "health"]
ENTRYPOINT ["/delos-ps-server"]
