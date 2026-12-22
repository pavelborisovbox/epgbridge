FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY *.go ./
COPY web ./web
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /epgbridge .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=build /epgbridge /usr/local/bin/epgbridge
ENV DATA_DIR=/data LISTEN=:8080 INGRESS_LISTEN=:8099
VOLUME /data
EXPOSE 8080 8099
ENTRYPOINT ["/usr/local/bin/epgbridge"]
