FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/scanner ./cmd/scanner \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/radar ./cmd/radar

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /out/scanner /usr/local/bin/scanner
COPY --from=build /out/radar /usr/local/bin/radar
