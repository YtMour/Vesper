package rootd

// register_snapshotops.go — the M2.3 snapshot op family. Four typed ops,
// all privilege: root (the agent state directory holds agent.db, the mTLS
// material and the rootd state).
//
// Filesystem is the state: stamp dirs under the backup root, manifest last.
// A dir without a MANIFEST is unfinished and delete refuses it.

import (
	"context"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/snapshotops"
)

// RegisterSnapshotOps installs the four snapshot ops on the root registry.
func RegisterSnapshotOps(reg *RootRegistry, b snapshotops.Backend) error {
	if err := reg.Register(&RootSpec{
		Name:   "snapshot.create",
		Params: &vespercv1.SnapshotCreateRequest{},
		Result: &vespercv1.SnapshotCreateResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SnapshotCreateRequest)
			item, err := b.Create(r.GetDirs(), r.GetName(), r.GetMaxBytes())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SnapshotCreateResponse{
				Stamp: item.Stamp,
				Path:  item.Stamp,
				Size:  item.Size,
				Files: item.Files,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "snapshot.list",
		Params: &vespercv1.SnapshotListRequest{},
		Result: &vespercv1.SnapshotListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			items, err := b.List()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.SnapshotListResponse{}
			for _, it := range items {
				out.Snapshots = append(out.Snapshots, &vespercv1.SnapshotItem{
					Stamp: it.Stamp, Name: it.Name, Created: it.Created,
					Size: it.Size, Files: it.Files,
					HasManifest: it.HasManifest, MacValid: it.MacValid,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "snapshot.delete",
		Params: &vespercv1.SnapshotDeleteRequest{},
		Result: &vespercv1.SnapshotDeleteResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			stamp := req.(*vespercv1.SnapshotDeleteRequest).GetStamp()
			freed, err := b.Delete(stamp)
			if err != nil {
				return nil, err
			}
			return &vespercv1.SnapshotDeleteResponse{Stamp: stamp, FreedBytes: freed}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "snapshot.s3.check",
		Params: &vespercv1.SnapshotS3CheckRequest{},
		Result: &vespercv1.SnapshotS3CheckResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			st, err := b.S3Check()
			if err != nil {
				return nil, err
			}
			return &vespercv1.SnapshotS3CheckResponse{
				Configured: st.Configured, Bucket: st.Bucket, Prefix: st.Prefix,
				Endpoint: st.Endpoint, Region: st.Region, Tool: st.Tool,
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "snapshot.recover",
		Params: &vespercv1.SnapshotRecoverRequest{},
		Result: &vespercv1.SnapshotRecoverResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SnapshotRecoverRequest)
			n, err := b.Recover(r.GetStamp(), r.GetForce())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SnapshotRecoverResponse{Stamp: r.GetStamp(), Restored: n}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "snapshot.upload",
		Params: &vespercv1.SnapshotUploadRequest{},
		Result: &vespercv1.SnapshotUploadResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.SnapshotUploadRequest)
			remote, err := b.Upload(r.GetStamp(), r.GetRemoteDir())
			if err != nil {
				return nil, err
			}
			return &vespercv1.SnapshotUploadResponse{Stamp: r.GetStamp(), RemotePath: remote}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "snapshot.manifest",
		Params: &vespercv1.SnapshotManifestRequest{},
		Result: &vespercv1.SnapshotManifestResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			stamp := req.(*vespercv1.SnapshotManifestRequest).GetStamp()
			content, err := b.Manifest(stamp)
			if err != nil {
				return nil, err
			}
			return &vespercv1.SnapshotManifestResponse{Stamp: stamp, Content: content}, nil
		},
	}); err != nil {
		return err
	}

	return nil
}
