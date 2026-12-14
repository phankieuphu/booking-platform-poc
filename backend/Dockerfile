# Builds the api, worker, migrate, and seed binaries into one small image.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget && adduser -D -u 10001 app
COPY --from=build /out/ /usr/local/bin/
COPY --from=api openapi.yaml /app/api/openapi.yaml
USER app
WORKDIR /app
EXPOSE 8080
CMD ["api"]
