FROM golang:1.25 AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -o /pricing-svc .

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=builder /pricing-svc /pricing-svc
USER nonroot
ENTRYPOINT ["/pricing-svc"]
