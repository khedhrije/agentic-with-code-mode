FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/mcp-server ./cmd/mcp-server

FROM alpine:3.21
COPY --from=build /out/mcp-server /usr/local/bin/mcp-server
USER 65534:65534
ENTRYPOINT ["mcp-server"]
