FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/scanner ./cmd/scanner \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/radar ./cmd/radar \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/arena ./cmd/arena

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /out/scanner /usr/local/bin/scanner
COPY --from=build /out/radar /usr/local/bin/radar
COPY --from=build /out/arena /usr/local/bin/arena
