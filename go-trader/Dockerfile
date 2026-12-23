FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/scanner ./cmd/scanner \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/radar ./cmd/radar \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/arena ./cmd/arena \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/guard ./cmd/guard \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/squad-engine ./cmd/squad-engine \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/squad-parity-report ./cmd/squad-parity-report \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/gold-h4-live ./cmd/gold-h4-live

FROM alpine:3.20
RUN apk add --no-cache ca-certificates
COPY --from=build /out/scanner /usr/local/bin/scanner
COPY --from=build /out/radar /usr/local/bin/radar
COPY --from=build /out/arena /usr/local/bin/arena
COPY --from=build /out/guard /usr/local/bin/guard
COPY --from=build /out/squad-engine /usr/local/bin/squad-engine
COPY --from=build /out/squad-parity-report /usr/local/bin/squad-parity-report
COPY --from=build /out/gold-h4-live /usr/local/bin/gold-h4-live
