FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/sandbox ./cmd/sandbox

# Hardened runtime: no ca-certificates (plain HTTP on the internal network
# only, no TLS and no outbound access), non-root user, read-only rootfs.
FROM alpine:3.21
COPY --from=build /out/sandbox /usr/local/bin/sandbox
USER 65534:65534
EXPOSE 8081
ENTRYPOINT ["sandbox"]
