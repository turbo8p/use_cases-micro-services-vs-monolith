FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /payment-service .

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /payment-service /payment-service
EXPOSE 8084 9084
ENTRYPOINT ["/payment-service"]
