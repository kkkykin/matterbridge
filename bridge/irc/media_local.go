package birc

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/matterbridge-org/matterbridge/bridge/config"
)

func validateMediaUploadPath(dir string) error {
	if dir == "" {
		return nil
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("%w: cannot open MediaUploadPath: %w", errIRCMedia, err)
	}

	return root.Close()
}

// Everything after media:// is a relative path, including the first component.
// Decode once so filenames containing spaces or URL delimiters can be escaped.
func localMediaPath(address string) (string, error) {
	relative, ok := strings.CutPrefix(address, "media://")
	if !ok || strings.ContainsAny(relative, "?#") {
		return "", fmt.Errorf("%w: invalid local media reference", errIRCMedia)
	}

	relative, err := url.PathUnescape(relative)
	if err != nil || !filepath.IsLocal(relative) || strings.Contains(relative, "\\") ||
		strings.IndexFunc(relative, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: invalid local media path", errIRCMedia)
	}

	for part := range strings.SplitSeq(relative, "/") {
		if part == ".." {
			return "", fmt.Errorf("%w: local media path cannot contain parent directory components", errIRCMedia)
		}
	}

	return filepath.FromSlash(relative), nil
}

func (b *Birc) readLocalMedia(ctx context.Context, address, name string) (config.FileInfo, error) {
	var file config.FileInfo

	err := ctx.Err()
	if err != nil {
		return file, err
	}

	relative, err := localMediaPath(address)
	if err != nil {
		return file, err
	}

	dir := b.GetString("MediaUploadPath")
	if dir == "" {
		return file, fmt.Errorf("%w: MediaUploadPath is disabled", errIRCMedia)
	}

	if name == "" {
		name = filepath.Base(relative)
	}

	name = mediaFilename(name)

	err = b.checkMediaFilename(name)
	if err != nil {
		return file, err
	}

	limit := b.GetInt("MediaDownloadSize")
	if limit == 0 {
		limit = 1000000
	}

	source, err := openLocalMedia(dir, relative, limit)
	if err != nil {
		return file, err
	}
	defer func() { _ = source.Close() }()

	data, err := io.ReadAll(io.LimitReader(source, int64(limit)+1))
	if err != nil {
		return file, err
	}

	if len(data) > limit {
		return file, fmt.Errorf("%w: exceeds MediaDownloadSize", errIRCMedia)
	}

	err = ctx.Err()
	if err != nil {
		return file, err
	}

	return config.FileInfo{Name: name, Data: &data, Size: int64(len(data)), URL: address}, nil
}

func openLocalMedia(dir, relative string, limit int) (*os.File, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	// Reject special files before opening so a FIFO cannot block a worker.
	info, err := root.Stat(relative)
	if err != nil {
		return nil, err
	}

	err = checkLocalMediaFile(info, limit)
	if err != nil {
		return nil, err
	}

	source, err := root.Open(relative)
	if err != nil {
		return nil, err
	}

	info, err = source.Stat()
	if err == nil {
		err = checkLocalMediaFile(info, limit)
	}

	if err != nil {
		_ = source.Close()
		return nil, err
	}

	return source, nil
}

func checkLocalMediaFile(info os.FileInfo, limit int) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: local media must be a regular file", errIRCMedia)
	}

	if info.Size() > int64(limit) {
		return fmt.Errorf("%w: exceeds MediaDownloadSize", errIRCMedia)
	}

	return nil
}
