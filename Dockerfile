FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /forwarder ./cmd/forwarder

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /forwarder /forwarder
ENTRYPOINT ["/forwarder"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 CMD ["/forwarder","healthcheck"]
