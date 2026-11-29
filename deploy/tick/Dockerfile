FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY cmd/moth-tick/ ./cmd/moth-tick/
COPY internal/scheduler/ ./internal/scheduler/
RUN CGO_ENABLED=0 go build -trimpath -o /moth-tick ./cmd/moth-tick

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /moth-tick /moth-tick
USER 65532:65532
ENTRYPOINT ["/moth-tick"]
