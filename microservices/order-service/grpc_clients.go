// gRPC clients for downstream services.
// When COMM_MODE=grpc, the checkout flow uses these instead of HTTP.
//
// Both modes exercise the same logical steps; the difference is transport:
//
//	HTTP mode:  TCP + HTTP/1.1 + JSON  (new connection or keep-alive)
//	gRPC mode:  TCP + HTTP/2 + JSON    (multiplexed, persistent connection)
//
// Overhead components measured by Experiment 0:
//   - Serialization:   JSON.Marshal / JSON.Unmarshal
//   - Transport:       TCP framing, HTTP/2 headers, flow control
//   - Connection mgmt: dial, connection pool, keepalive
//   - Retry/timeout:   deadline propagation, status codes
package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	_ "github.com/demo/order-service/codec" // registers JSON codec

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// ── Message types (mirror the server-side types) ────────────────────────────

type grpcExistsRequest  struct{ ID string `json:"id"` }
type grpcExistsResponse struct{ Exists bool `json:"exists"` }

type grpcGetProductRequest struct{ ID string `json:"id"` }
type grpcGetProductResponse struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

type grpcProcessRequest struct {
	OrderID string  `json:"order_id"`
	Amount  float64 `json:"amount"`
}
type grpcProcessResponse struct {
	PaymentID string `json:"payment_id"`
	Status    string `json:"status"`
}

// ── Client wrappers ──────────────────────────────────────────────────────────

type grpcUserClient struct{ conn *grpc.ClientConn }
type grpcProductClient struct{ conn *grpc.ClientConn }
type grpcPaymentClient struct{ conn *grpc.ClientConn }

func dialGRPC(addr string) (*grpc.ClientConn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return grpc.DialContext(ctx, addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.CallContentSubtype("json")),
	)
}

func newGRPCClients(userAddr, productAddr, paymentAddr string) (*grpcUserClient, *grpcProductClient, *grpcPaymentClient, error) {
	uc, err := dialGRPC(userAddr)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("dial user grpc: %w", err)
	}
	pc, err := dialGRPC(productAddr)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("dial product grpc: %w", err)
	}
	payc, err := dialGRPC(paymentAddr)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("dial payment grpc: %w", err)
	}
	slog.Info("gRPC clients connected",
		"user", userAddr, "product", productAddr, "payment", paymentAddr)
	return &grpcUserClient{uc}, &grpcProductClient{pc}, &grpcPaymentClient{payc}, nil
}

func (c *grpcUserClient) Exists(ctx context.Context, id string) (bool, error) {
	req := &grpcExistsRequest{ID: id}
	resp := &grpcExistsResponse{}
	err := c.conn.Invoke(ctx, "/demo.UserService/Exists", req, resp)
	return resp.Exists, err
}

func (c *grpcProductClient) GetProduct(ctx context.Context, id string) (*grpcGetProductResponse, error) {
	req := &grpcGetProductRequest{ID: id}
	resp := &grpcGetProductResponse{}
	err := c.conn.Invoke(ctx, "/demo.ProductService/GetProduct", req, resp)
	return resp, err
}

func (c *grpcPaymentClient) ProcessPayment(ctx context.Context, orderID string, amount float64) (*grpcProcessResponse, error) {
	req := &grpcProcessRequest{OrderID: orderID, Amount: amount}
	resp := &grpcProcessResponse{}
	err := c.conn.Invoke(ctx, "/demo.PaymentService/ProcessPayment", req, resp)
	return resp, err
}
