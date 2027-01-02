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
			info, err := b.Create(ctx, r.GetDomain(), r.GetRoot(), r.GetPort(), r.GetTemplate())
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
		Name:   "site.update",
		Params: &vespercv1.SiteUpdateRequest{},
		Result: &vespercv1.SiteUpdateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteUpdateRequest)
			info, err := b.Update(ctx, r.GetDomain(), r.GetContent())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteUpdateResponse{Domain: info.Domain, File: info.File}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.logs",
		Params: &vespercv1.SiteLogsRequest{},
		Result: &vespercv1.SiteLogsResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteLogsRequest)
			content, path, err := b.Logs(ctx, r.GetDomain(), r.GetLines())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteLogsResponse{Domain: r.GetDomain(), Content: content, Path: path}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.certbot",
		Params: &vespercv1.SiteCertbotRequest{},
		Result: &vespercv1.SiteCertbotResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteCertbotRequest)
			certPath, keyPath, file, err := b.Certbot(ctx, r.GetDomain(), r.GetEmail(), r.GetStaging())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteCertbotResponse{
				Domain: r.GetDomain(), CertPath: certPath, KeyPath: keyPath, File: file,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.proxy",
		Params: &vespercv1.SiteProxyRequest{},
		Result: &vespercv1.SiteProxyResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteProxyRequest)
			info, err := b.Proxy(ctx, r.GetDomain(), r.GetUpstream())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteProxyResponse{Domain: info.Domain, Upstream: r.GetUpstream(), File: info.File}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.domains",
		Params: &vespercv1.SiteDomainsRequest{},
		Result: &vespercv1.SiteDomainsResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteDomainsRequest)
			names, err := b.Domains(ctx, r.GetDomain(), r.GetNames())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteDomainsResponse{Domain: r.GetDomain(), Names: names}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.recycle.list",
		Params: &vespercv1.SiteRecycleListRequest{},
		Result: &vespercv1.SiteRecycleListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			entries, err := b.RecycleList()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SiteRecycleListResponse{}
			for _, e := range entries {
				out.Entries = append(out.Entries, &vespercv1.SiteRecycleEntry{
					Name: e.Name, Domain: e.Domain, Created: e.Created,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.recycle.purge",
		Params: &vespercv1.SiteRecyclePurgeRequest{},
		Result: &vespercv1.SiteRecyclePurgeResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteRecyclePurgeRequest)
			n, err := b.RecyclePurge(r.GetName())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteRecyclePurgeResponse{Name: r.GetName(), Removed: n}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.ssl",
		Params: &vespercv1.SiteSSLRequest{},
		Result: &vespercv1.SiteSSLResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteSSLRequest)
			info, err := b.SSL(ctx, r.GetDomain(), r.GetCertFile(), r.GetKeyFile())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteSSLResponse{
				Domain: info.Domain, File: info.File,
				CertFile: r.GetCertFile(), KeyFile: r.GetKeyFile(),
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "site.ssl.off",
		Params: &vespercv1.SiteSSLOffRequest{},
		Result: &vespercv1.SiteSSLOffResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SiteSSLOffRequest)
			info, err := b.SSLOff(ctx, r.GetDomain())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SiteSSLOffResponse{Domain: info.Domain, File: info.File}, nil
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
