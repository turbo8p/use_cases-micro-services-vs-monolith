// Package grpc provides a JSON codec for google.golang.org/grpc.
//
// This allows gRPC services to use plain Go structs (no protobuf/protoc required)
// while still exercising the full gRPC transport: HTTP/2, flow control, headers,
// connection multiplexing, and framing. The overhead numbers are representative
// because the dominant costs are network and marshaling, not proto vs JSON.
package grpc

import (
	"encoding/json"

	"google.golang.org/grpc/encoding"
)

func init() {
	encoding.RegisterCodec(JSONCodec{})
}

// JSONCodec implements encoding.Codec for gRPC using JSON.
type JSONCodec struct{}

func (JSONCodec) Marshal(v interface{}) ([]byte, error) {
	return json.Marshal(v)
}

func (JSONCodec) Unmarshal(data []byte, v interface{}) error {
	return json.Unmarshal(data, v)
}

func (JSONCodec) Name() string { return "json" }
