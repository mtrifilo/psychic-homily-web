# A supported Go release, since this server is on a public domain. It does not
# follow the backend's Go version.
FROM golang:1.27-alpine AS builder
WORKDIR /src
COPY go.mod *.go ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /alert-relay .

# The binary is static and needs only the certificate roots, to verify Discord.
FROM scratch
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=builder /alert-relay /alert-relay
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/alert-relay"]
