package snapshotops

// s3.go — the S3Compatible storage provider (ADR-0015). The Put path
// shells out to aws-cli / s3cmd when present (the VPS has neither by
// default, but the interface is the contract): Put uploads the stamp's
// tarball + manifest to s3://<bucket>/<prefix>/<stamp>/.
//
// Config comes from the environment (VESPER_S3_BUCKET, VESPER_S3_PREFIX,
// VESPER_S3_ENDPOINT for MinIO-style endpoints, VESPER_S3_REGION).
// Credentials are the usual aws chain (env / ~/.aws / instance profile).

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// S3Provider stores snapshots in an S3-compatible bucket.
type S3Provider struct {
	Bucket   string
	Prefix   string
	Endpoint string
	Region   string
}

// NewS3Provider reads the config from the environment; ok=false when
// VESPER_S3_BUCKET is unset.
func NewS3Provider() (*S3Provider, bool) {
	bucket := os.Getenv("VESPER_S3_BUCKET")
	if bucket == "" {
		return nil, false
	}
	return &S3Provider{
		Bucket:   bucket,
		Prefix:   strings.Trim(os.Getenv("VESPER_S3_PREFIX"), "/"),
		Endpoint: os.Getenv("VESPER_S3_ENDPOINT"),
		Region:   os.Getenv("VESPER_S3_REGION"),
	}, true
}

func (p *S3Provider) Name() string { return "s3" }

// uri is the s3:// URI for a stamp.
func (p *S3Provider) uri(stamp string) string {
	prefix := p.Prefix
	if prefix != "" {
		prefix += "/"
	}
	return fmt.Sprintf("s3://%s/%s%s", p.Bucket, prefix, stamp)
}

// Put uploads the stamp's tarball + manifest.
func (p *S3Provider) Put(stampDir string) (string, error) {
	stamp := filepath.Base(stampDir)
	tool, err := exec.LookPath("aws")
	if err != nil {
		tool, err = exec.LookPath("s3cmd")
		if err != nil {
			return "", fmt.Errorf("aws/s3cmd 都不在 PATH")
		}
	}
	dst := p.uri(stamp)
	for _, name := range []string{TarName, ManifestName} {
		src := filepath.Join(stampDir, name)
		if _, err := os.Stat(src); err != nil {
			continue
		}
		target := dst + "/" + name
		var cmd *exec.Cmd
		if filepath.Base(tool) == "aws" {
			args := []string{"s3", "cp", src, target}
			if p.Endpoint != "" {
				args = append(args, "--endpoint-url", p.Endpoint)
			}
			if p.Region != "" {
				args = append(args, "--region", p.Region)
			}
			cmd = exec.Command(tool, args...)
		} else {
			cmd = exec.Command(tool, "put", src, target)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
		defer cancel()
		cmd = exec.CommandContext(ctx, tool, cmd.Args[1:]...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return "", fmt.Errorf("%s %s: %v %s", tool, name, err, trimTail(string(out)))
		}
	}
	return dst, nil
}

func trimTail(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 512 {
		s = s[len(s)-512:]
	}
	return s
}
