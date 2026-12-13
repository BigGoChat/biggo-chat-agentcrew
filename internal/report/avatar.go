package report

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Resolve the actual working directory independently of GIT_DIR and
// GIT_WORK_TREE. Only a parent of this project can supply its artwork.
func projectRoot(dir string) string {
	current, err := filepath.EvalSymlinks(dir)
	if dir == "" || err != nil {
		return ""
	}
	for top := current; ; top = filepath.Dir(top) {
		if info, err := os.Lstat(filepath.Join(top, ".git")); err == nil && (info.IsDir() || info.Mode().IsRegular()) {
			return top
		}
		if filepath.Dir(top) == top {
			return current
		}
	}
}

const maxImage = 1 << 20

// Only conventional project artwork, never an arbitrary image found by
// walking the work tree. An unreadable directory is not evidence of removal.
func avatar(root *os.Root, project string) ([]byte, string, bool) {
	if root == nil {
		return nil, "", false
	}
	for _, base := range []string{
		"agentcrew", "logo", "icon",
		"docs/images/" + project + "-icon", "docs/images/agentcrew-icon",
		"public/logo", "assets/logo",
		"public/app-icon", "app-icon", "apple-touch-icon",
		"webapp/channels/src/images/favicon/android-chrome-192x192",
		"public/android-chrome-192x192", "public/favicon", "favicon",
	} {
		for _, ext := range []string{".png", ".jpg", ".jpeg"} {
			name := base + ext
			data, err := readIcon(root, name)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
					continue
				}
				return nil, "", false
			}
			if icon := thumbnail(data); icon != nil {
				return icon, "image/png", true
			}
		}
	}
	return nil, "", true
}

// Inspect components relative to pinned directories. Even a link that
// resolves inside the project must not select an unrelated private image.
func readIcon(root *os.Root, name string) ([]byte, error) {
	for {
		part, rest, more := strings.Cut(name, "/")
		info, err := root.Lstat(part)
		if err != nil {
			return nil, err
		}
		if more {
			if !info.IsDir() {
				return nil, nil
			}
			child, err := root.OpenRoot(part)
			if err != nil {
				return nil, err
			}
			defer child.Close()
			actual, err := child.Stat(".")
			if err != nil || !os.SameFile(info, actual) {
				return nil, os.ErrInvalid
			}
			root, name = child, rest
			continue
		}
		if !info.Mode().IsRegular() || info.Size() > maxImage {
			return nil, nil
		}
		file, err := root.OpenFile(part, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		actual, err := file.Stat()
		if err != nil || !os.SameFile(info, actual) {
			return nil, os.ErrInvalid
		}
		return io.ReadAll(io.LimitReader(file, maxImage+1))
	}
}

// Strip metadata and trailing bytes locally. Decode only after bounding
// both the input and the allocation implied by the image header.
func thumbnail(data []byte) []byte {
	if len(data) > maxImage {
		return nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || cfg.Width > 2048 || cfg.Height > 2048 {
		return nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	side := min(cfg.Width, cfg.Height)
	dst := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			dst.Set(x, y, src.At((cfg.Width-side)/2+x*side/128, (cfg.Height-side)/2+y*side/128))
		}
	}
	var buf bytes.Buffer
	if png.Encode(&buf, dst) != nil {
		return nil
	}
	return buf.Bytes()
}
