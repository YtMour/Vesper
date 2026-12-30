package rootd

// register_siteops.go — the M2.3 site op family (batch 5, the site
// write surface). Three typed ops, all privilege: root — sites-available
// and sites-enabled are two of rootd's ReadWritePaths drop-in entries.
//
//   site.read   — one vhost file
//   site.create — render + symlink + nginx -t + reload, rollback on fail
//   site.remove — unlink + delete + nginx -t + reload, restore on fail

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/siteops"
)

// RegisterSiteOps installs the three site ops on the root registry.
func RegisterSiteOps(reg *RootRegistry, b siteops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "site.create",
		Params: &vespercv1.SiteCreateRequest{},
		Result: &vespercv1.SiteCreateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteCreateRequest)
			info, err := b.Create(ctx, r.GetDomain(), r.GetRoot(), r.GetPort())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteCreateResponse{
				Domain: info.Domain, File: info.File, Root: info.Root, Listen: info.Listen,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.remove",
		Params: &vespercv1.SiteRemoveRequest{},
		Result: &vespercv1.SiteRemoveResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteRemoveRequest)
			info, err := b.Remove(ctx, r.GetDomain())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteRemoveResponse{Domain: info.Domain, File: info.File}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.read",
		Params: &vespercv1.SiteReadRequest{},
		Result: &vespercv1.SiteReadResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteReadRequest)
			content, err := b.Read(ctx, r.GetDomain())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteReadResponse{
				Domain: r.GetDomain(),
				File:   "/etc/nginx/sites-available/" + r.GetDomain(),
				Content: content,
			}, nil
		},
	}); err != nil {
		return err
	}
	return nil
}
