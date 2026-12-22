package opregistry

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
)

func dummySpec(name string) *Spec {
	return &Spec{
		Name:        name,
		ParamsProto: &vespercv1.SysInfoRequest{},
		ResultProto: &vespercv1.SysInfoResponse{},
		Risk:        "read",
		Privilege:   "agent",
		Handler: func(ctx context.Context, req proto.Message) (proto.Message, error) {
			return req, nil
		},
	}
}

func TestRegisterGetNames(t *testing.T) {
	r := New()
	if err := r.Register(dummySpec("sys.info")); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(dummySpec("sys.uptime")); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(dummySpec("sys.info")); err == nil {
		t.Error("duplicate accepted")
	}
	s, ok := r.Get("sys.info")
	if !ok || s.Risk != "read" {
		t.Errorf("get: %+v", s)
	}
	if _, ok := r.Get("ghost"); ok {
		t.Error("ghost found")
	}
	names := r.Names()
	if len(names) != 2 || names[0] != "sys.info" || names[1] != "sys.uptime" {
		t.Errorf("names: %v", names)
	}
}
