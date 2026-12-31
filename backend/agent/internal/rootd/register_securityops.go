package rootd

// register_securityops.go — the M2.3 security op family (batch 3). Five
// typed ops, all privilege: root (sshd_config spans sshd_config.d and
// fail2ban-client speaks root-only sockets).
//
//   sshd.config / fail2ban.status — reads
//   sshd.validate / sshd.action / fail2ban.action — writes
//
// Lockout rule: sshd restart requires force and re-validates the config
// first; a failed restart drops the operator's SSH session.

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/secops"
)

// RegisterSecurityOps installs the five security ops on the root registry.
func RegisterSecurityOps(reg *RootRegistry, b secops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "sshd.config",
		Params: &vespercv1.SshdConfigRequest{},
		Result: &vespercv1.SshdConfigResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			res, err := b.SshdConfig()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SshdConfigResponse{
				Effective:  res.Effective,
				ConfigPath: res.Path,
			}
			for _, d := range res.Directives {
				out.Directives = append(out.Directives, &vespercv1.SshdDirective{
					Key: d.Key, Value: d.Value, File: d.File,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sshd.validate",
		Params: &vespercv1.SshdValidateRequest{},
		Result: &vespercv1.SshdValidateResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			ok, out, err := b.SshdValidate()
			if err != nil {
				return nil, err
			}
			return &vespercv1.SshdValidateResponse{Ok: ok, Output: out}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sshd.action",
		Params: &vespercv1.SshdActionRequest{},
		Result: &vespercv1.SshdActionResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SshdActionRequest)
			out, err := b.SshdAction(ctx, r.GetAction(), r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SshdActionResponse{Action: r.GetAction(), Output: out}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "fail2ban.status",
		Params: &vespercv1.Fail2BanStatusRequest{},
		Result: &vespercv1.Fail2BanStatusResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			res, err := b.F2BStatus()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.Fail2BanStatusResponse{
				Installed: res.Installed, Running: res.Running, Version: res.Version,
			}
			for _, j := range res.Jails {
				out.Jails = append(out.Jails, &vespercv1.F2BJail{
					Name: j.Name, CurrentlyFailed: j.CurrentlyFailed,
					TotalFailed: j.TotalFailed, CurrentlyBanned: j.CurrentlyBanned,
					TotalBanned: j.TotalBanned, BannedIps: j.BannedIPs,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "sshd.set",
		Params: &vespercv1.SshdSetRequest{},
		Result: &vespercv1.SshdSetResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SshdSetRequest)
			file, err := b.SshdSet(ctx, r.GetKey(), r.GetValue())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SshdSetResponse{Key: r.GetKey(), Value: r.GetValue(), File: file}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "fail2ban.install",
		Params: &vespercv1.Fail2BanInstallRequest{},
		Result: &vespercv1.Fail2BanInstallResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.Fail2BanInstallRequest)
			installed, out, err := b.F2BInstall(ctx, r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.Fail2BanInstallResponse{Installed: installed, Output: out}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cert.list",
		Params: &vespercv1.CertListRequest{},
		Result: &vespercv1.CertListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			installed, certs, err := b.Certs()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.CertListResponse{Installed: installed}
			for _, c := range certs {
				out.Certs = append(out.Certs, &vespercv1.CertInfo{
					Domain: c.Domain, Sans: c.SANs, CertPath: c.CertPath,
					KeyPath: c.KeyPath, Expiry: c.Expiry, Status: c.Status,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cert.issue",
		Params: &vespercv1.CertIssueRequest{},
		Result: &vespercv1.CertIssueResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CertIssueRequest)
			domain, certPath, keyPath, err := b.CertIssue(ctx, r.GetDomain(), r.GetEmail(), r.GetStaging())
			if err != nil {
				return nil, err
			}
			return &vespercv1.CertIssueResponse{
				Domain: domain, CertPath: certPath, KeyPath: keyPath,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "fail2ban.action",
		Params: &vespercv1.Fail2BanActionRequest{},
		Result: &vespercv1.Fail2BanActionResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.Fail2BanActionRequest)
			out, err := b.F2BAction(ctx, r.GetJail(), r.GetAction(), r.GetIp())
			if err != nil {
				return nil, err
			}
			return &vespercv1.Fail2BanActionResponse{
				Jail: r.GetJail(), Action: r.GetAction(), Ip: r.GetIp(), Output: out,
			}, nil
		},
	}); err != nil {
		return err
	}
	return nil
}