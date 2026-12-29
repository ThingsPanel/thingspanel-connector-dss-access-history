FROM golang:1.22-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/connector .

FROM alpine:3.20
ARG VERSION=1.1.1
LABEL org.opencontainers.image.version=$VERSION
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 app && mkdir -p /var/lib/dss-access-history && chown app /var/lib/dss-access-history && chmod 0700 /var/lib/dss-access-history
COPY --from=build /out/connector /app/connector
COPY LICENSE THIRD_PARTY.md /app/
COPY licenses /app/licenses
USER 10001
ENV CONNECTOR_LISTEN_ADDR=:9001 DSS_STATE_DIR=/var/lib/dss-access-history
EXPOSE 9001
ENTRYPOINT ["/app/connector"]
