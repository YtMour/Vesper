package rootd

// register_fileops.go — the M2.3 file manager op family. Eight typed ops
// (list/stat/read/write/mkdir/remove/move/chmod), all privilege: root: the
// panel manages the whole filesystem. Every handler runs the web-supplied
// path through fileops.ValidatePath FIRST: ".." elements, backslashes and
// control characters fail loudly instead of being cleaned away.

import (
	"os"
	"context"
	"strconv"

	"google.golang.org/protobuf/proto"

	vespercv1 "github.com/vesper/vesper/api/gen/vesper/v1"
	"github.com/vesper/vesper/backend/agent/internal/fileops"
)

// RegisterFileOps installs the eight fileops on the root registry.
func RegisterFileOps(reg *RootRegistry, b fileops.Backend) error {
	entryDTO := func(e fileops.Entry) *vespercv1.FileEntry {
		return &vespercv1.FileEntry{
			Name: e.Name, IsDir: e.IsDir, IsLink: e.IsLink, Size: e.Size,
			Mode: e.Mode, ModTime: e.ModTime.UTC().Format("2006-01-02T15:04:05Z07:00"),
		}
	}
	if err := reg.Register(&RootSpec{
		Name:   "file.list",
		Params: &vespercv1.FileListRequest{},
		Result: &vespercv1.FileListResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			p, err := fileops.ValidatePath(req.(*vespercv1.FileListRequest).GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			res, err := b.List(p)
			if err != nil {
				return nil, err
			}
			out := &vespercv1.FileListResponse{Path: res.Path, Parent: res.Parent, Truncated: res.Truncated}
			for _, e := range res.Entries {
				out.Entries = append(out.Entries, entryDTO(e))
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.stat",
		Params: &vespercv1.FileStatRequest{},
		Result: &vespercv1.FileStatResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			p, err := fileops.ValidatePath(req.(*vespercv1.FileStatRequest).GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			e, err := b.Stat(p)
			if err != nil {
				return nil, err
			}
			e.Name = pathBase(p)
			return &vespercv1.FileStatResponse{Path: p, Entry: entryDTO(e)}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.read",
		Params: &vespercv1.FileReadRequest{},
		Result: &vespercv1.FileReadResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			p, err := fileops.ValidatePath(req.(*vespercv1.FileReadRequest).GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			res, err := b.Read(p)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileReadResponse{
				Path: p, Content: res.Content, Size: res.Size, Truncated: res.Truncated,
				ModTime: res.ModTime.UTC().Format("2006-01-02T15:04:05Z07:00"),
			}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.write",
		Params: &vespercv1.FileWriteRequest{},
		Result: &vespercv1.FileWriteResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileWriteRequest)
			p, err := fileops.ValidatePath(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			n, err := b.Write(p, r.GetContent())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileWriteResponse{Path: p, Size: n}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.mkdir",
		Params: &vespercv1.FileMkdirRequest{},
		Result: &vespercv1.FileMkdirResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			p, err := fileops.ValidatePath(req.(*vespercv1.FileMkdirRequest).GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			if err := b.Mkdir(p); err != nil {
				return nil, err
			}
			return &vespercv1.FileMkdirResponse{Path: p}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.remove",
		Params: &vespercv1.FileRemoveRequest{},
		Result: &vespercv1.FileRemoveResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			rr := req.(*vespercv1.FileRemoveRequest)
			p, err := fileops.ValidatePath(rr.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			if rr.GetRecursive() {
				if _, err := b.RemoveRecursive(p); err != nil {
					return nil, err
				}
				return &vespercv1.FileRemoveResponse{Path: p}, nil
			}
			if err := b.Remove(p); err != nil {
				return nil, err
			}
			return &vespercv1.FileRemoveResponse{Path: p}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.move",
		Params: &vespercv1.FileMoveRequest{},
		Result: &vespercv1.FileMoveResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileMoveRequest)
			from, err := fileops.ValidatePath(r.GetFrom())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			to, err := fileops.ValidatePath(r.GetTo())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			if err := b.Move(from, to); err != nil {
				return nil, err
			}
			return &vespercv1.FileMoveResponse{From: from, To: to}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.share",
		Params: &vespercv1.FileShareRequest{},
		Result: &vespercv1.FileShareResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileShareRequest)
			fi, err := os.Stat(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "not_found", Msg: "文件不存在：" + r.GetPath()}
			}
			if fi.IsDir() {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: "目录不能分享（M2.16：只分享文件）"}
			}
			return &vespercv1.FileShareResponse{Size: fi.Size(), Mode: uint32(fi.Mode().Perm())}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.history.list",
		Params: &vespercv1.FileHistoryListRequest{},
		Result: &vespercv1.FileHistoryListResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileHistoryListRequest)
			items, err := b.HistoryList(r.GetPath(), int(r.GetLimit()))
			if err != nil {
				return nil, err
			}
			out := &vespercv1.FileHistoryListResponse{}
			for _, m := range items {
				out.Items = append(out.Items, &vespercv1.FileHistoryItem{
					Id: m.ID, Path: m.Path, Size: m.Size, Mode: m.Mode, Ts: m.Ts,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.history.restore",
		Params: &vespercv1.FileHistoryRestoreRequest{},
		Result: &vespercv1.FileHistoryRestoreResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileHistoryRestoreRequest)
			p, n, err := b.HistoryRestore(r.GetId())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileHistoryRestoreResponse{Path: p, Size: n}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.copy",
		Params: &vespercv1.FileCopyRequest{},
		Result: &vespercv1.FileCopyResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileCopyRequest)
			from, err := fileops.ValidatePath(r.GetFrom())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			to, err := fileops.ValidatePath(r.GetTo())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			size, err := b.Copy(from, to)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileCopyResponse{From: from, To: to, Size: size}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.chown",
		Params: &vespercv1.FileChownRequest{},
		Result: &vespercv1.FileChownResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileChownRequest)
			p, err := fileops.ValidatePath(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			_ = p
			user, group, err := b.Chown(r.GetPath(), r.GetUser(), r.GetGroup())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileChownResponse{Path: r.GetPath(), User: user, Group: group}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.compress",
		Params: &vespercv1.FileCompressRequest{},
		Result: &vespercv1.FileCompressResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileCompressRequest)
			if _, err := fileops.ValidatePath(r.GetPath()); err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			archive, size, err := b.Compress(r.GetPath(), r.GetFormat())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileCompressResponse{Path: archive, Size: strconv.FormatInt(size, 10)}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.decompress",
		Params: &vespercv1.FileDecompressRequest{},
		Result: &vespercv1.FileDecompressResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileDecompressRequest)
			if _, err := fileops.ValidatePath(r.GetPath()); err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			if r.GetDest() != "" {
				if _, err := fileops.ValidatePath(r.GetDest()); err != nil {
					return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
				}
			}
			dest, err := b.Decompress(r.GetPath(), r.GetDest())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileDecompressResponse{Path: r.GetPath(), Dest: dest}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.recycle",
		Params: &vespercv1.FileRecycleRequest{},
		Result: &vespercv1.FileRecycleResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileRecycleRequest)
			p, err := fileops.ValidatePath(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			name, err := b.Recycle(p)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileRecycleResponse{Path: p, Entry: name}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.recycle.list",
		Params: &vespercv1.FileRecycleListRequest{},
		Result: &vespercv1.FileRecycleListResponse{},
		Handler: func(ctx context.Context, _ proto.Message, _ string) (proto.Message, error) {
			entries, err := b.RecycleList()
			if err != nil {
				return nil, err
			}
			out := &vespercv1.FileRecycleListResponse{}
			for _, e := range entries {
				out.Entries = append(out.Entries, &vespercv1.FileRecycleEntry{
					Name: e.Name, Created: e.Created, IsDir: e.IsDir, Size: e.Size,
				})
			}
			return out, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.recycle.purge",
		Params: &vespercv1.FileRecyclePurgeRequest{},
		Result: &vespercv1.FileRecyclePurgeResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileRecyclePurgeRequest)
			n, err := b.RecyclePurge(r.GetName())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileRecyclePurgeResponse{Name: r.GetName(), Removed: n}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.upload",
		Params: &vespercv1.FileUploadRequest{},
		Result: &vespercv1.FileUploadResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileUploadRequest)
			p, err := fileops.ValidatePath(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			size, err := b.Upload(p, r.GetContentB64())
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileUploadResponse{Path: p, Size: size}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.download",
		Params: &vespercv1.FileDownloadRequest{},
		Result: &vespercv1.FileDownloadResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileDownloadRequest)
			p, err := fileops.ValidatePath(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			text, b64, size, err := b.Download(p)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileDownloadResponse{Path: p, Content: text, ContentB64: b64, Size: size}, nil
		},
	}); err != nil {
		return err
	}

	if err := reg.Register(&RootSpec{
		Name:   "file.chmod",
		Params: &vespercv1.FileChmodRequest{},
		Result: &vespercv1.FileChmodResponse{},
		Handler: func(ctx context.Context, req proto.Message, _ string) (proto.Message, error) {
			r := req.(*vespercv1.FileChmodRequest)
			p, err := fileops.ValidatePath(r.GetPath())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			mode, err := fileops.ParseMode(r.GetMode())
			if err != nil {
				return nil, &fileops.CodeError{Code: "validation_failed", Msg: err.Error()}
			}
			mode, err = b.Chmod(p, mode)
			if err != nil {
				return nil, err
			}
			return &vespercv1.FileChmodResponse{Path: p, Mode: mode}, nil
		},
	}); err != nil {
		return err
	}

	return nil
}

// pathBase is the last element of an absolute path.
func pathBase(p string) string {
	if i := len(p) - 1; i >= 0 && p[i] == '/' {
		p = p[:i]
	}
	for i := len(p) - 1; i >= 0; i-- {
		if p[i] == '/' {
			return p[i+1:]
		}
	}
	return p
}
