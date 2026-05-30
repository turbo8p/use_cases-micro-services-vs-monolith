FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /product-service .

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /product-service /product-service
EXPOSE 8082 9082
ENTRYPOINT ["/product-service"]
