// Command peerprobe dials rootd's UDS directly and invokes one op — the
// acceptance tool for the SO_PEERCRED matrix (C2): run it as root, as the
// agent user, or as nobody (runuser/setpriv) and compare the whitelist
// verdicts. Identity never rides the wire: rootd reads SO_PEERCRED on the
// accepted connection itself, so the caller's kernel identity is all that
// matters. The client side is plain insecure gRPC (the server's
// TransportCredentials reads the ucred regardless of client credentials).
//
// Exit code: 0 when the op returned ok, 2 otherwise (script-friendly).
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

func main() {
	sock := flag.String("sock", "/run/vesper/root.sock", "rootd UDS path")
	op := flag.String("op", "canary.whoami", "registry op name (any string; unknown ops exercise the reject path)")
	params := flag.String("params", "{}", "per-op params as JSON")
	rawParams := flag.String("raw-params", "", "hex-encoded raw params bytes (bypasses protojson — exercises rootd param_invalid with wire-level garbage)")
	idem := flag.String("idem", fmt.Sprintf("peerprobe-%d", time.Now().UnixNano()), "idempotency key")
	timeout := flag.Duration("timeout", 10*time.Second, "dial+invoke deadline")
	flag.Parse()

	paramsMsg, err := buildParams(*op, *params, *rawParams)
	if err != nil {
		fmt.Fprintln(os.Stderr, "params:", err)
		os.Exit(1)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	conn, err := grpc.NewClient("unix://"+*sock, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		fmt.Fprintln(os.Stderr, "dial:", err)
		os.Exit(1)
	}
	defer func() { _ = conn.Close() }()

	cli := vespercv1.NewPrivilegedServiceClient(conn)
	resp, err := cli.Invoke(ctx, &vespercv1.PrivilegedRequest{
		Op:             *op,
		Params:         paramsMsg,
		IdempotencyKey: *idem,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "invoke: %v\n", err)
		os.Exit(2)
	}

	if !resp.Ok {
		_, _ = fmt.Fprintf(os.Stdout, "op=%s ok=false error_code=%s error=%s duration_ms=%d\n",
			*op, resp.ErrorCode, resp.Error, resp.DurationMs)
		os.Exit(2)
	}

	out, mErr := renderResult(*op, resp.Result)
	if mErr != nil {
		_, _ = fmt.Fprintf(os.Stdout, "op=%s ok=true (raw result, %d bytes)\n", *op, len(resp.Result))
		os.Exit(0)
	}
	_, _ = fmt.Fprintf(os.Stdout, "op=%s ok=true intent_persisted=%t duration_ms=%d result=%s\n",
		*op, resp.IntentPersisted, resp.DurationMs, out)
}

// buildParams resolves the per-op params JSON into the registry's declared
// request type. -raw-params (hex) bypasses protojson entirely: the bytes go
// on the wire as-is, so rootd's param_invalid path is reachable from a typed
// client (the raw-wire probe).
func buildParams(op, paramsJSON, rawHex string) ([]byte, error) {
	if rawHex != "" {
		b, err := hex.DecodeString(rawHex)
		if err != nil {
			return nil, fmt.Errorf("raw-params hex: %w", err)
		}
		return b, nil
	}
	var msg proto.Message
	switch op {
	case "canary.mark":
		r := &vespercv1.CanaryMarkRequest{}
		if err := protojson.Unmarshal([]byte(paramsJSON), r); err != nil {
			return nil, fmt.Errorf("canary.mark params: %w", err)
		}
		msg = r
	case "canary.whoami":
		msg = &vespercv1.CanaryWhoamiRequest{}
		if paramsJSON != "{}" {
			return nil, fmt.Errorf("canary.whoami takes no params (got %q)", paramsJSON)
		}
	default:
		msg = &vespercv1.CanaryWhoamiRequest{} // shape only; rootd rejects the op name
	}
	return proto.Marshal(msg)
}

func renderResult(op string, result []byte) (string, error) {
	var msg proto.Message
	switch op {
	case "canary.mark":
		msg = &vespercv1.CanaryMarkResponse{}
	case "canary.whoami":
		msg = &vespercv1.CanaryWhoamiResponse{}
	default:
		return "", fmt.Errorf("unknown result op %q", op)
	}
	if err := proto.Unmarshal(result, msg); err != nil {
		return "", err
	}
	b, err := protojson.Marshal(msg)
	if err != nil {
		return "", err
	}
	return string(b), nil
}
