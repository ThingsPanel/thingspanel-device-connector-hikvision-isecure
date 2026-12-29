FROM golang:1.22-alpine AS build
WORKDIR /src
ENV GOMAXPROCS=2
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG APP=connector
RUN if [ "$APP" = "mock-service" ]; then CGO_ENABLED=0 go build -p 2 -trimpath -ldflags="-s -w" -o /out/app ./cmd/mock-service; else CGO_ENABLED=0 go build -p 2 -trimpath -ldflags="-s -w" -o /out/app .; fi

FROM alpine:3.20
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 app && mkdir -p /data && chown app /data
COPY --from=build /out/app /app
COPY --from=build /usr/local/go/LICENSE /licenses/Go-LICENSE
COPY LICENSE THIRD_PARTY_NOTICES.md /licenses/
COPY licenses/ /licenses/dependencies/
USER 10001:10001
EXPOSE 9001 9443
ENTRYPOINT ["/app"]
