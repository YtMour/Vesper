// Package gen is the buf-generated protobuf/gRPC contract layer (ADR-0008:
// proto is the single contract source; api/gen is produced by
// scripts/gen-proto.sh and never hand-edited).
module github.com/vesper/vesper/api/gen

go 1.26.0

require (
	google.golang.org/grpc v1.86.0
	google.golang.org/protobuf v1.36.12
)

require (
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261202194610-22e8acf14972 // indirect
)
