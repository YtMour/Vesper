package rootd

// register_compose.go — the M2.2 Compose op family (PHASE2_DOCKER_DESIGN
// Part B). Nine root ops (the tenth, compose.file.read, is a Central DB
// read that never reaches the agent): every project op re-validates its
// registry-resolved ref (project charset / absolute cleaned working_dir /
// jail-contained file name) BEFORE any exec or socket call, and actions run
// through the execx argv lane — `docker compose`, no shell, no compose-go.
//
// Audit: up/down/restart/pull/file.write are Destructive → intent-first +
// result pair; the file.write audit carries content_sha256 + size + path,
// never the body (B.6 — secrets live in the Central version table only).
//
// Exit semantics: a non-zero compose CLI exit rides back as
// ComposeActionResult.ExitCode with the merged output (the operator needs
// the diagnostic to decide on rollback); only timeout / spawn failures
// become typed errors (compose_timeout / compose_error / validation_failed).

import (
	"context"
	"time"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/composeops"
)

// RegisterComposeOps installs the nine Compose ops on the root registry.
// b is the backend surface — ExecBackend in production, a fake in tests.
func RegisterComposeOps(reg *RootRegistry, b composeops.Backend) error {
	register := func(spec *RootSpec) error { return reg.Register(spec) }

	refOf := func(project, workingDir, fileName string) composeops.ProjectRef {
		return composeops.ProjectRef{Project: project, WorkingDir: workingDir, FileName: fileName}
	}

	if err := register(&RootSpec{
		Name:   "compose.project.list",
		Params: &vespercv1.ComposeProjectListRequest{},
		Result: &vespercv1.ComposeProjectListResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			rows, err := b.Projects(ctx)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ComposeProjectListResponse{
				Projects: make([]*vespercv1.ComposeProjectRow, 0, len(rows)),
			}
			for _, r := range rows {
				out.Projects = append(out.Projects, &vespercv1.ComposeProjectRow{
					Name: r.Name, ContainersTotal: r.ContainersTotal,
					ContainersRunning: r.ContainersRunning,
					WorkingDir:        r.WorkingDir, ConfigFiles: r.ConfigFiles,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "compose.project.status",
		Params: &vespercv1.ComposeProjectStatusRequest{},
		Result: &vespercv1.ComposeProjectStatusResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ComposeProjectStatusRequest)
			ref := refOf(r.GetProject(), r.GetWorkingDir(), r.GetFileName())
			if err := composeops.ValidateRef(ref); err != nil {
				return nil, err
			}
			rows, err := b.Status(ctx, ref)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ComposeProjectStatusResponse{
				Project:  ref.Project,
				Services: make([]*vespercv1.ComposeServiceStatus, 0, len(rows)),
			}
			for _, s := range rows {
				out.Services = append(out.Services, &vespercv1.ComposeServiceStatus{
					Service: s.Service, ContainerId: s.ContainerID, Name: s.Name,
					Image: s.Image, State: s.State, Status: s.Status, Ports: s.Ports,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	// action registers one CLI subcommand family; each is Destructive
	// (intent-first audit) with its own timeout bound. The four request
	// types are distinct protos sharing the ref shape — reached through a
	// getter interface, not reflection.
	type refGetter interface {
		GetProject() string
		GetWorkingDir() string
		GetFileName() string
	}
	type timeoutGetter interface{ GetTimeout() int64 }

	// boundTimeout clamps the proto timeout field (0 = default) to seconds.
	boundTimeout := func(req proto.Message, def, max int64) (int64, error) {
		rg, ok := req.(timeoutGetter)
		if !ok {
			return def, nil
		}
		d, err := composeops.BoundTimeout(rg.GetTimeout(), def, max)
		if err != nil {
			return 0, err
		}
		return int64(d.Seconds()), nil
	}

	action := func(name string, params proto.Message, result proto.Message,
		timeout func(req proto.Message) (int64, error),
		call func(ctx context.Context, b composeops.Backend, ref composeops.ProjectRef, timeoutSec int64) (*composeops.ActionResult, error),
	) error {
		return register(&RootSpec{
			Name:        name,
			Params:      params,
			Result:      result,
			Destructive: true,
			Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
				rg, ok := req.(refGetter)
				if !ok {
					return nil, &composeops.CodeError{Code: composeops.CodeInvalid, Msg: name + ": params shape"}
				}
				ref := refOf(rg.GetProject(), rg.GetWorkingDir(), rg.GetFileName())
				if err := composeops.ValidateRef(ref); err != nil {
					return nil, err
				}
				t, err := timeout(req)
				if err != nil {
					return nil, err
				}
				res, err := call(ctx, b, ref, t)
				if err != nil {
					return nil, err
				}
				return &vespercv1.ComposeActionResult{
					Project: ref.Project, Action: res.Action, ExitCode: int64(res.ExitCode),
					Output: res.Output, Truncated: res.Truncated,
				}, nil
			},
		})
	}

	upCall := func(ctx context.Context, b composeops.Backend, ref composeops.ProjectRef, t int64) (*composeops.ActionResult, error) {
		return b.Up(ctx, ref, time.Duration(t)*time.Second)
	}
	downCall := func(ctx context.Context, b composeops.Backend, ref composeops.ProjectRef, t int64) (*composeops.ActionResult, error) {
		return b.Down(ctx, ref, time.Duration(t)*time.Second)
	}
	restartCall := func(ctx context.Context, b composeops.Backend, ref composeops.ProjectRef, t int64) (*composeops.ActionResult, error) {
		return b.Restart(ctx, ref, time.Duration(t)*time.Second)
	}
	pullCall := func(ctx context.Context, b composeops.Backend, ref composeops.ProjectRef, t int64) (*composeops.ActionResult, error) {
		return b.Pull(ctx, ref, time.Duration(t)*time.Second)
	}

	if err := action("compose.project.up",
		&vespercv1.ComposeProjectUpRequest{}, &vespercv1.ComposeActionResult{},
		func(req proto.Message) (int64, error) { return boundTimeout(req, 120, 3600) },
		upCall,
	); err != nil {
		return err
	}
	if err := action("compose.project.down",
		&vespercv1.ComposeProjectDownRequest{}, &vespercv1.ComposeActionResult{},
		func(req proto.Message) (int64, error) { return boundTimeout(req, 120, 3600) },
		downCall,
	); err != nil {
		return err
	}
	if err := action("compose.project.restart",
		&vespercv1.ComposeProjectRestartRequest{}, &vespercv1.ComposeActionResult{},
		func(req proto.Message) (int64, error) { return boundTimeout(req, 120, 3600) },
		restartCall,
	); err != nil {
		return err
	}
	if err := action("compose.project.pull",
		&vespercv1.ComposeProjectPullRequest{}, &vespercv1.ComposeActionResult{},
		func(req proto.Message) (int64, error) { return boundTimeout(req, 600, 7200) },
		pullCall,
	); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "compose.project.logs",
		Params: &vespercv1.ComposeProjectLogsRequest{},
		Result: &vespercv1.ComposeProjectLogsResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ComposeProjectLogsRequest)
			ref := refOf(r.GetProject(), r.GetWorkingDir(), r.GetFileName())
			if err := composeops.ValidateRef(ref); err != nil {
				return nil, err
			}
			tail, err := composeops.BoundTail(r.GetTail())
			if err != nil {
				return nil, err
			}
			res, err := b.Logs(ctx, ref, tail)
			if err != nil {
				return nil, err
			}
			return &vespercv1.ComposeProjectLogsResponse{
				Project: ref.Project, Logs: res.Logs, Truncated: res.Truncated, Bytes: res.Bytes,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:        "compose.file.write",
		Params:      &vespercv1.ComposeFileWriteRequest{},
		Result:      &vespercv1.ComposeFileWriteResponse{},
		Destructive: true,
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ComposeFileWriteRequest)
			ref := refOf(r.GetProject(), r.GetWorkingDir(), r.GetFileName())
			if err := composeops.ValidateRef(ref); err != nil {
				return nil, err
			}
			// Audit anchor: the sha256 + size + path ride the result; the
			// body itself stays out of the audit trail (B.6).
			res, err := b.WriteFile(ctx, ref, r.GetContent(), r.GetAllowPrivileged())
			if err != nil {
				return nil, err
			}
			return &vespercv1.ComposeFileWriteResponse{
				Project: ref.Project, Path: res.Path, Bytes: res.Bytes,
				ContentSha256: res.ContentSHA256,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := register(&RootSpec{
		Name:   "compose.file.validate",
		Params: &vespercv1.ComposeFileValidateRequest{},
		Result: &vespercv1.ComposeFileValidateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.ComposeFileValidateRequest)
			ref := refOf("", r.GetWorkingDir(), r.GetFileName())
			// validate has no project name to check (content-only preview);
			// working_dir is optional context for the env_file jail check.
			if r.GetWorkingDir() != "" {
				if err := composeops.ValidateWorkingDir(r.GetWorkingDir()); err != nil {
					return nil, err
				}
			}
			if r.GetContent() == "" {
				return nil, &composeops.CodeError{
					Code: composeops.CodeInvalid, Msg: "content: empty",
				}
			}
			report, err := b.ValidateFile(ctx, ref, r.GetContent(), r.GetAllowPrivileged())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.ComposeFileValidateResponse{Valid: report.Valid}
			for _, i := range report.Issues {
				out.Issues = append(out.Issues, &vespercv1.ComposeValidateIssue{
					Severity: i.Severity, Path: i.Path, Line: i.Line, Message: i.Message,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	return nil
}
