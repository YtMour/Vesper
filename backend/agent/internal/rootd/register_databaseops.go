package rootd

// register_databaseops.go — the M2.3 database op family (batch 2). Six
// typed ops, all privilege: root (the CLIs run as root and fall back to
// `sudo -u postgres`; dumps land in rootd's dump directory).
//
//   db.list / db.databases / db.users — reads
//   db.create / db.drop / db.dump     — writes, "dbops" lock

import (
	"context"
	"strconv"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/dbops"
)

// RegisterDatabaseOps installs the six database ops on the root registry.
func RegisterDatabaseOps(reg *RootRegistry, b dbops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "db.list",
		Params: &vespercv1.DbListRequest{},
		Result: &vespercv1.DbListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			items, err := b.List()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.DbListResponse{}
			for _, it := range items {
				out.Instances = append(out.Instances, &vespercv1.DbEngineInstance{
					Engine: it.Engine, Installed: it.Installed, Running: it.Running,
					Version: it.Version, Port: strconv.Itoa(it.Port),
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.databases",
		Params: &vespercv1.DbDatabasesRequest{},
		Result: &vespercv1.DbDatabasesResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbDatabasesRequest)
			list, err := b.Databases(ctx, r.GetEngine())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.DbDatabasesResponse{}
			for _, d := range list {
				out.Databases = append(out.Databases, &vespercv1.DbDatabaseInfo{
					Name: d.Name, Size: strconv.FormatInt(d.Size, 10),
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.users",
		Params: &vespercv1.DbUsersRequest{},
		Result: &vespercv1.DbUsersResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbUsersRequest)
			list, err := b.Users(ctx, r.GetEngine())
			if err != nil {
				return nil, err
			}
			out := &vespercv1.DbUsersResponse{}
			for _, u := range list {
				out.Users = append(out.Users, &vespercv1.DbUserInfo{Name: u.Name, Host: u.Host})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.create",
		Params: &vespercv1.DbCreateRequest{},
		Result: &vespercv1.DbCreateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbCreateRequest)
			if err := b.Create(ctx, r.GetEngine(), r.GetName()); err != nil {
				return nil, err
			}
			return &vespercv1.DbCreateResponse{Engine: r.GetEngine(), Name: r.GetName()}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.drop",
		Params: &vespercv1.DbDropRequest{},
		Result: &vespercv1.DbDropResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbDropRequest)
			if err := b.Drop(ctx, r.GetEngine(), r.GetName()); err != nil {
				return nil, err
			}
			return &vespercv1.DbDropResponse{Engine: r.GetEngine(), Name: r.GetName()}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.query",
		Params: &vespercv1.DbQueryRequest{},
		Result: &vespercv1.DbQueryResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbQueryRequest)
			out, err := b.Query(ctx, r.GetEngine(), r.GetDatabase(), r.GetSql())
			if err != nil {
				return nil, err
			}
			return &vespercv1.DbQueryResponse{Engine: r.GetEngine(), Output: out}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.user.create",
		Params: &vespercv1.DbUserCreateRequest{},
		Result: &vespercv1.DbUserCreateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbUserCreateRequest)
			if err := b.UserCreate(ctx, r.GetEngine(), r.GetName(), r.GetPassword()); err != nil {
				return nil, err
			}
			return &vespercv1.DbUserCreateResponse{Engine: r.GetEngine(), Name: r.GetName()}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.user.drop",
		Params: &vespercv1.DbUserDropRequest{},
		Result: &vespercv1.DbUserDropResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbUserDropRequest)
			if err := b.UserDrop(ctx, r.GetEngine(), r.GetName()); err != nil {
				return nil, err
			}
			return &vespercv1.DbUserDropResponse{Engine: r.GetEngine(), Name: r.GetName()}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.user.grant",
		Params: &vespercv1.DbUserGrantRequest{},
		Result: &vespercv1.DbUserGrantResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbUserGrantRequest)
			if err := b.UserGrant(ctx, r.GetEngine(), r.GetName(), r.GetDatabase(), r.GetPrivileges()); err != nil {
				return nil, err
			}
			return &vespercv1.DbUserGrantResponse{
				Engine: r.GetEngine(), Name: r.GetName(),
				Database: r.GetDatabase(), Privileges: r.GetPrivileges(),
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "db.dump",
		Params: &vespercv1.DbDumpRequest{},
		Result: &vespercv1.DbDumpResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.DbDumpRequest)
			info, err := b.Dump(ctx, r.GetEngine(), r.GetName())
			if err != nil {
				return nil, err
			}
			return &vespercv1.DbDumpResponse{
				Engine: r.GetEngine(), Name: r.GetName(),
				File: info.File, Size: strconv.FormatInt(info.Size, 10),
			}, nil
		},
	}); err != nil {
		return err
	}
	return nil
}