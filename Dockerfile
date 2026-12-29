FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/connector .
RUN mkdir -p /out/licenses && cp -R licenses/. /out/licenses/ && for f in LICENSE LICENSES.md LICENSE_SCOPE.md LICENSE_SCOPE.json NOTICE NOTICE.md THIRD_PARTY.md THIRD_PARTY_LICENSES.md THIRD_PARTY_NOTICES.md; do if [ -f "$f" ]; then cp "$f" /out/licenses/; fi; done && if [ -d third_party ]; then cp -R third_party /out/licenses/third_party; fi
FROM alpine:3.20
RUN apk add --no-cache ca-certificates && adduser -D -H -u 10001 app && mkdir -p /var/lib/dss-access-history && chown app /var/lib/dss-access-history && chmod 0700 /var/lib/dss-access-history
COPY --from=build /out/licenses /licenses
COPY --from=build /out/connector /app/connector
USER 10001:10001
ENV CONNECTOR_LISTEN_ADDR=:9001 DSS_STATE_DIR=/var/lib/dss-access-history
EXPOSE 9001
ENTRYPOINT ["/app/connector"]
