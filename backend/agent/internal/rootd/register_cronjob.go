package rootd

// register_cronjob.go — the M2.3 cronjob op family. Seven fixed typed ops,
// all privilege: root: the job state lives under rootd's directory and the
// rendered file is /etc/cron.d/vesper (root-owned, system cron reads it).
//
// rootd-side validation (SECURITY_DESIGN §2): create/update re-validate
// name/spec/command before persisting; render re-checks the schedule of
// every enabled job on write (a hand-edited state file cannot smuggle a
// bad line into cron.d). Audit: mutations journal their result; run is
// write-risk (the command is already authorized by sitting in the job
// list); logs/list are reads.

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/cronjobops"
)

// RegisterCronjobOps installs the seven cronjob ops on the root registry.
func RegisterCronjobOps(reg *RootRegistry, b cronjobops.Backend) error {
	jobDTO := func(j cronjobops.Job) *vespercv1.Cronjob {
		return &vespercv1.Cronjob{
			Id: j.ID, Name: j.Name, Spec: j.Spec, Command: j.Command,
			Enabled: j.Enabled, CreatedAt: j.CreatedAt,
		}
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.list",
		Params: &vespercv1.CronjobListRequest{},
		Result: &vespercv1.CronjobListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			jobs, synced, nextID, err := b.List(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.CronjobListResponse{FileSynced: synced, NextId: nextID}
			for _, j := range jobs {
				out.Jobs = append(out.Jobs, jobDTO(j))
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.create",
		Params: &vespercv1.CronjobCreateRequest{},
		Result: &vespercv1.CronjobCreateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CronjobCreateRequest)
			job, err := b.Create(ctx, r.GetName(), r.GetSpec(), r.GetCommand())
			if err != nil {
				return nil, err
			}
			return &vespercv1.CronjobCreateResponse{Job: jobDTO(job)}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.update",
		Params: &vespercv1.CronjobUpdateRequest{},
		Result: &vespercv1.CronjobUpdateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CronjobUpdateRequest)
			job, err := b.Update(ctx, r.GetId(), r.GetName(), r.GetSpec(), r.GetCommand())
			if err != nil {
				return nil, err
			}
			return &vespercv1.CronjobUpdateResponse{Job: jobDTO(job)}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.toggle",
		Params: &vespercv1.CronjobToggleRequest{},
		Result: &vespercv1.CronjobToggleResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CronjobToggleRequest)
			job, err := b.Toggle(ctx, r.GetId(), r.GetEnabled())
			if err != nil {
				return nil, err
			}
			return &vespercv1.CronjobToggleResponse{Job: jobDTO(job)}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.remove",
		Params: &vespercv1.CronjobRemoveRequest{},
		Result: &vespercv1.CronjobRemoveResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CronjobRemoveRequest)
			if err := b.Remove(ctx, r.GetId()); err != nil {
				return nil, err
			}
			return &vespercv1.CronjobRemoveResponse{Id: r.GetId()}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.run",
		Params: &vespercv1.CronjobRunRequest{},
		Result: &vespercv1.CronjobRunResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CronjobRunRequest)
			res, err := b.Run(ctx, r.GetId())
			if err != nil {
				return nil, err
			}
			return &vespercv1.CronjobRunResponse{
				Id: r.GetId(), ExitCode: int32(res.ExitCode),
				Output: res.Output, Truncated: res.Truncated, DurationMs: res.DurationMS,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "cronjob.logs",
		Params: &vespercv1.CronjobLogsRequest{},
		Result: &vespercv1.CronjobLogsResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.CronjobLogsRequest)
			res, err := b.Logs(ctx, r.GetId(), r.GetTail())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.CronjobLogsResponse{
				Id: r.GetId(), Truncated: res.Truncated, SizeBytes: res.SizeBytes,
				ModifiedAt: res.ModifiedAt,
			}
			out.Lines = append(out.Lines, res.Lines...)
			return out, nil
		},
	}); err != nil {
		return err
	}

	return nil
}
