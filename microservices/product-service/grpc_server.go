package main

import (
	"context"
	"database/sql"
	"log/slog"
	"net"

	_ "github.com/demo/product-service/codec"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type GetProductRequest struct {
	ID string `json:"id"`
}

type ProductGRPCResponse struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Price float64 `json:"price"`
	Stock int     `json:"stock"`
}

type ListProductsRequest struct{}

type ListProductsResponse struct {
	Products []*ProductGRPCResponse `json:"products"`
}

type ProductGRPCServer interface {
	GetProduct(context.Context, *GetProductRequest) (*ProductGRPCResponse, error)
	ListProducts(context.Context, *ListProductsRequest) (*ListProductsResponse, error)
}

var productServiceDesc = grpc.ServiceDesc{
	ServiceName: "demo.ProductService",
	HandlerType: (*ProductGRPCServer)(nil),
	Methods: []grpc.MethodDesc{
		{MethodName: "GetProduct",   Handler: _ProductService_GetProduct_Handler},
		{MethodName: "ListProducts", Handler: _ProductService_ListProducts_Handler},
	},
	Streams: []grpc.StreamDesc{},
}

func _ProductService_GetProduct_Handler(srv interface{}, ctx context.Context, dec func(interface{}) error, _ grpc.UnaryServerInterceptor) (interface{}, error) {
	req := new(GetProductRequest)
	if err := dec(req); err != nil {
		return nil, err
	}
	return srv.(ProductGRPCServer).GetProduct(ctx, req)
}

func _ProductService_ListProducts_Handler(srv interface{}, ctx context.Context, dec func(interface{}) error, _ grpc.UnaryServerInterceptor) (interface{}, error) {
	req := new(ListProductsRequest)
	if err := dec(req); err != nil {
		return nil, err
	}
	return srv.(ProductGRPCServer).ListProducts(ctx, req)
}

type productGRPCImpl struct {
	db *sql.DB
}

func (s *productGRPCImpl) GetProduct(_ context.Context, req *GetProductRequest) (*ProductGRPCResponse, error) {
	p := &ProductGRPCResponse{}
	err := s.db.QueryRow(`SELECT id, name, price, stock FROM products WHERE id=$1`, req.ID).
		Scan(&p.ID, &p.Name, &p.Price, &p.Stock)
	if err == sql.ErrNoRows {
		return nil, status.Errorf(codes.NotFound, "product %s not found", req.ID)
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "db: %v", err)
	}
	return p, nil
}

func (s *productGRPCImpl) ListProducts(_ context.Context, _ *ListProductsRequest) (*ListProductsResponse, error) {
	rows, err := s.db.Query(`SELECT id, name, price, stock FROM products ORDER BY name LIMIT 50`)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "db: %v", err)
	}
	defer rows.Close()
	var products []*ProductGRPCResponse
	for rows.Next() {
		p := &ProductGRPCResponse{}
		rows.Scan(&p.ID, &p.Name, &p.Price, &p.Stock)
		products = append(products, p)
	}
	return &ListProductsResponse{Products: products}, rows.Err()
}

func startGRPCServer(db *sql.DB, addr string) {
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("grpc listen failed", "addr", addr, "error", err)
		return
	}
	srv := grpc.NewServer()
	srv.RegisterService(&productServiceDesc, &productGRPCImpl{db: db})
	slog.Info("product-service gRPC listening", "addr", addr)
	if err := srv.Serve(lis); err != nil {
		slog.Error("grpc serve error", "error", err)
	}
}
