package rootd

// register_nginxops.go — the M2.3 nginx op family (batch 4, the site
// surface). Three typed ops, all privilege: root (nginx -t and the
// reload signal need root; sites-enabled spans the config tree).
//
//   nginx.status / nginx.vhosts — reads
//   nginx.action                — write, "nginx" lock; restart requires
//                                 force and re-runs nginx -t first

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/nginxops"
)

// RegisterNginxOps installs the three nginx ops on the root registry.
func RegisterNginxOps(reg *RootRegistry, b nginxops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "nginx.status",
		Params: &vespercv1.NginxStatusRequest{},
		Result: &vespercv1.NginxStatusResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			res, err := b.Status()
			if err != nil {
				return nil, err
			}
			return &vespercv1.NginxStatusResponse{
				Installed: res.Installed, Running: res.Running, Version: res.Version,
				ConfigPath: res.ConfigPath, Unit: res.Unit,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "nginx.vhosts",
		Params: &vespercv1.NginxVhostsRequest{},
		Result: &vespercv1.NginxVhostsResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			vhosts, err := b.Vhosts()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.NginxVhostsResponse{}
			for _, v := range vhosts {
				out.Vhosts = append(out.Vhosts, &vespercv1.NginxVhost{
					Listen: v.Listen, ServerName: v.ServerName, Root: v.Root,
					Ssl: v.SSL, File: v.File,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "nginx.logs",
		Params: &vespercv1.NginxLogsRequest{},
		Result: &vespercv1.NginxLogsResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.NginxLogsRequest)
			content, path, err := b.Logs(ctx, r.GetFile(), r.GetLines())
			if err != nil {
				return nil, err
			}
			return &vespercv1.NginxLogsResponse{Path: path, Content: content}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "nginx.logrotate",
		Params: &vespercv1.NginxLogrotateRequest{},
		Result: &vespercv1.NginxLogrotateResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			path, content, sites, err := b.Logrotate()
			if err != nil {
				return nil, err
			}
			return &vespercv1.NginxLogrotateResponse{Path: path, Content: content, Sites: sites}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "nginx.action",
		Params: &vespercv1.NginxActionRequest{},
		Result: &vespercv1.NginxActionResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.NginxActionRequest)
			out, err := b.Action(ctx, r.GetAction(), r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.NginxActionResponse{Action: r.GetAction(), Output: out}, nil
		},
	}); err != nil {
		return err
	}
	return nil
}
