// Package attach validates and stores uploaded files.
package attach

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"cougarchat/internal/store"
	"cougarchat/internal/textextract"
)

const (
	MaxImageBytes = 10 << 20
	MaxFileBytes  = 20 << 20
)

var ErrUnsupported = errors.New("unsupported file type: images, PDFs and text/code files are supported")

var imageTypes = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
	"image/gif":  ".gif",
}

// Save stores data under uploadsDir/<userID>/ and records it.
func Save(ctx context.Context, st *store.Store, uploadsDir string, userID int64, filename string, data []byte) (*store.Attachment, error) {
	filename = cleanName(filename)
	sniffed := http.DetectContentType(data)
	a := &store.Attachment{ID: store.NewID(), UserID: userID, Filename: filename, Size: int64(len(data))}
	var ext string
	switch {
	case imageTypes[sniffed] != "":
		if len(data) > MaxImageBytes {
			return nil, fmt.Errorf("image is larger than %d MB", MaxImageBytes>>20)
		}
		a.Kind, a.Mime, ext = "image", sniffed, imageTypes[sniffed]
	case sniffed == "application/pdf":
		text, err := textextract.PDF(data)
		if err != nil {
			return nil, err
		}
		a.Kind, a.Mime, a.ExtractedText, ext = "file", "application/pdf", text, ".pdf"
	default:
		text, err := textextract.PlainText(data)
		if err != nil {
			return nil, ErrUnsupported
		}
		a.Kind, a.Mime, a.ExtractedText, ext = "file", "text/plain; charset=utf-8", text, ".txt"
	}
	if len(data) > MaxFileBytes {
		return nil, fmt.Errorf("file is larger than %d MB", MaxFileBytes>>20)
	}
	rel := filepath.Join(strconv.FormatInt(userID, 10), a.ID+ext)
	full := filepath.Join(uploadsDir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return nil, err
	}
	if err := os.WriteFile(full, data, 0o640); err != nil {
		return nil, err
	}
	a.Path = rel
	if err := st.CreateAttachment(ctx, a); err != nil {
		os.Remove(full)
		return nil, err
	}
	return a, nil
}

// RemoveUserDir deletes every upload of a user (after account deletion).
func RemoveUserDir(uploadsDir string, userID int64) error {
	return os.RemoveAll(filepath.Join(uploadsDir, strconv.FormatInt(userID, 10)))
}

func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == '/' {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." {
		name = "file"
	}
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120])
	}
	return name
}
