FROM golang:1.26-alpine3.23 AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .

RUN --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build \
    -trimpath \
    -ldflags="-w -s" \
    -o /out/api \
    ./cmd/api


FROM alpine:3.23 AS runner

RUN apk --no-cache add ca-certificates curl

WORKDIR /app

COPY --from=builder /out/api /app/api

USER 65532:65532

EXPOSE 8080

ENTRYPOINT ["/app/api"]
