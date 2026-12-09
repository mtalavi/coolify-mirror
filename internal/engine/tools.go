package engine

import (
	"archive/zip"
	"bytes"
	"compress/bzip2"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/mtalavi/coolify-mirror/internal/run"
)

// Helper programs the off-site features use. Both are free software in one
// file each (rclone: MIT, restic: BSD-2). When one is missing the tool
// installs the release pinned here and checks its SHA-256 first, so nothing
// unverified ever runs as root.

// ToolsDir is where helper programs are installed.
var ToolsDir = "/usr/local/bin"

type helperTool struct {
	Name    string
	Version string
	URL     map[string]string // by GOARCH
	SHA256  map[string]string // of the downloaded archive, by GOARCH
	unpack  func(archive []byte) ([]byte, error)
}

var toolRclone = helperTool{
	Name: "rclone", Version: "1.76.0",
	URL: map[string]string{
		"amd64": "https://downloads.rclone.org/v1.76.0/rclone-v1.76.0-linux-amd64.zip",
		"arm64": "https://downloads.rclone.org/v1.76.0/rclone-v1.76.0-linux-arm64.zip",
	},
	SHA256: map[string]string{
		"amd64": "b00f00b3266c3764413afe599d3ec316f6f43b3e0ea8a0bc1d186d2133e46df7",
		"arm64": "ee169016675e23a69d77240565133ff7dbc9b33d16fa8f7053d4af39f1eaeb78",
	},
	unpack: func(b []byte) ([]byte, error) {
		zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if filepath.Base(f.Name) == "rclone" && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, 400<<20))
			}
		}
		return nil, errors.New("the archive holds no rclone program")
	},
}

var toolRestic = helperTool{
	Name: "restic", Version: "0.20.0",
	URL: map[string]string{
		"amd64": "https://github.com/restic/restic/releases/download/v0.20.0/restic_0.20.0_linux_amd64.bz2",
		"arm64": "https://github.com/restic/restic/releases/download/v0.20.0/restic_0.20.0_linux_arm64.bz2",
	},
	SHA256: map[string]string{
		"amd64": "0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7",
		"arm64": "1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef",
	},
	unpack: func(b []byte) ([]byte, error) {
		return io.ReadAll(io.LimitReader(bzip2.NewReader(bytes.NewReader(b)), 400<<20))
	},
}

// ensureTool makes sure the helper program is installed; it returns true
// when it installed it now.
func ensureTool(ctx context.Context, t helperTool) (bool, error) {
	if run.Exists(t.Name) {
		return false, nil
	}
	url, sum := t.URL[runtime.GOARCH], t.SHA256[runtime.GOARCH]
	if url == "" || runtime.GOOS != "linux" {
		return false, fmt.Errorf("%s is not installed and cannot be installed automatically on %s/%s - install it by hand", t.Name, runtime.GOOS, runtime.GOARCH)
	}
	archive, err := download(ctx, url, 400<<20)
	if err != nil {
		return false, fmt.Errorf("%s is not installed and its download failed (%w) - install it by hand", t.Name, err)
	}
	got := sha256.Sum256(archive)
	if hex.EncodeToString(got[:]) != sum {
		return false, fmt.Errorf("the downloaded %s %s does not have the expected checksum - nothing was installed", t.Name, t.Version)
	}
	bin, err := t.unpack(archive)
	if err != nil {
		return false, fmt.Errorf("unpack %s: %w", t.Name, err)
	}
	if err := os.MkdirAll(ToolsDir, 0o755); err != nil {
		return false, err
	}
	dst := filepath.Join(ToolsDir, t.Name)
	tmp := dst + ".new"
	if err := os.WriteFile(tmp, bin, 0o755); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return false, err
	}
	if !run.Exists(t.Name) && !strings.Contains(os.Getenv("PATH"), ToolsDir) {
		_ = os.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+ToolsDir)
	}
	run.Logf("installed %s %s (checksum verified) to %s", t.Name, t.Version, dst)
	return true, nil
}

// EnsureRclone installs rclone when it is missing (checksum verified).
func EnsureRclone(ctx context.Context) (installed bool, err error) {
	return ensureTool(ctx, toolRclone)
}

// EnsureRestic installs restic when it is missing (checksum verified).
func EnsureRestic(ctx context.Context) (installed bool, err error) {
	return ensureTool(ctx, toolRestic)
}
