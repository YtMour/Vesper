package snapshotops

// storage.go — the ADR-0015 storage-provider skeleton. A Provider moves
// a snapshot's tarball + manifest to remote storage. LocalProvider is
// the first implementation (a directory path); S3 and friends land on
// the same interface later.

import (
	"os"
	"path/filepath"
)

// Provider is one storage destination.
type Provider interface {
	// Name identifies the provider ("local", "s3", ...).
	Name() string
	// Put copies the stamp's tarball + manifest into the provider.
	Put(stampDir string) (string, error)
}

// LocalProvider stores snapshots under a directory path.
type LocalProvider struct {
	Dir string
}

func NewLocalProvider(dir string) *LocalProvider { return &LocalProvider{Dir: dir} }

func (p *LocalProvider) Name() string { return "local" }

func (p *LocalProvider) Put(stampDir string) (string, error) {
	stamp := filepath.Base(stampDir)
	dst := filepath.Join(p.Dir, stamp)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return "", err
	}
	for _, name := range []string{TarName, ManifestName} {
		src := filepath.Join(stampDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return "", err
		}
		tmp := filepath.Join(dst, name+".tmp")
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return "", err
		}
		if err := os.Rename(tmp, filepath.Join(dst, name)); err != nil {
			return "", err
		}
	}
	return dst, nil
}
