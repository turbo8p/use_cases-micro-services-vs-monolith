package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net"
	"time"

	_ "github.com/demo/payment-service/codec"
	"github.com/google/uuid"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type ProcessPaymentRequest struct {
	OrderID string  `json:"order_id"`
	Amount  float64 `json:"amount"`
}

type ProcessPaymentResponse struct {
	PaymentID string  `json:"payment_id"`
	OrderID   string  `json:"order_id"`
	Amount    float64 `json:"amount"`
	Status    string  `json:"status"`
}

type PaymentGRPCServer interface {
	ProcessPayment(context.Context, *ProcessPaymentRequest) (*ProcessPaymentResponse, error)
}

var paymentServiceDesc = grpc.ServiceDesc{
	ServiceName: "demo.PaymentService",
	HandlerType: (*PaymentGRPCServer)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: "ProcessPayment", Handler: _PaymentService_Process_Handler},
	},
	Streams: []grpc.StreamDesc{},
}

func _PaymentService_Process_Handler(srv interface{}, ctx context.Context, dec func(interface{}) error, _ grpc.UnaryServerInterceptor) (interface{}, error) {
	req := new(ProcessPaymentRequest)
	if err := dec(req); err != nil {
		return nil, err
	}
	return srv.(PaymentGRPCServer).ProcessPayment(ctx, req)
}

type paymentGRPCImpl struct {
	db          *sql.DB
	mode        string
	delayMS     int
	failureMode string
}

func newPaymentGRPCImpl(db *sql.DB, mode string, delayMS int, failureMode string) *paymentGRPCImpl {
	return &paymentGRPCImpl{db: db, mode: mode, delayMS: delayMS, failureMode: failureMode}
}

func (s *paymentGRPCImpl) ProcessPayment(ctx context.Context, req *ProcessPaymentRequest) (*ProcessPaymentResponse, error) {
	switch s.failureMode {
	case "panic":
		panic("payment-service gRPC panic (injected)")
	case "error":
		return nil, status.Error(codes.Internal, "payment failed (injected)")
	case "timeout":
		select {
		case <-ctx.Done():
			return nil, status.Error(codes.Canceled, "canceled")
		case <-time.After(60 * time.Second):
		}
	}

	if s.delayMS > 0 {
		select {
		case <-ctx.Done():
			return nil, status.Error(codes.Canceled, "canceled")
		case <-time.After(time.Duration(s.delayMS) * time.Millisecond):
		}
	}

	if s.mode == "cpu_heavy" {
		cpuBurn(50 * time.Millisecond)
	}

	paymentID := uuid.NewString()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO payments (id, order_id, amount, status) VALUES ($1,$2,$3,'success')`,
		paymentID, req.OrderID, req.Amount,
	)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "db: %v", err)
	}

	return &ProcessPaymentResponse{
		PaymentID: paymentID,
		OrderID:   req.OrderID,
		Amount:    req.Amount,
		Status:    "success",
	}, nil
}

func startGRPCServer(db *sql.DB, addr, mode string, delayMS int, failureMode string) {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("grpc listen failed", "addr", addr, "error", err)
		return
	}
	srv := grpc.NewServer()
	srv.RegisterService(&paymentServiceDesc, newPaymentGRPCImpl(db, mode, delayMS, failureMode))
	slog.Info("payment-service gRPC listening", "addr", addr, "mode", mode)
	if err := srv.Serve(lis); err != nil {
		slog.Error("grpc serve error", "error", err)
	}
}
