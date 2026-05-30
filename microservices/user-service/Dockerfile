FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o /user-service .

FROM alpine:3.19
RUN apk add --no-cache ca-certificates
COPY --from=builder /user-service /user-service
EXPOSE 8081 9081
ENTRYPOINT ["/user-service"]
