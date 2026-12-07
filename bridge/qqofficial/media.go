package qqofficial

import (
	"bytes"
	"context"
	"crypto/md5" // QQ's upload protocol requires these content checksums.
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/url"
	"path"
	"strings"

	_ "golang.org/x/image/webp"
)

func urlPath(value string) string { return url.PathEscape(value) }

func imageExtension(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	return ""
}

func imageMarkdown(data []byte, link string) string {
	info, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || info.Width <= 0 || info.Height <= 0 {
		return "![图片](" + link + ")"
	}
	return fmt.Sprintf("![图片 #%dpx #%dpx](%s)", info.Width, info.Height, link)
}

func fileName(name string) string {
	name = path.Base(strings.ReplaceAll(cleanName(name), "\\", "/"))
	if name == "" || name == "." || name == ".." || name == "/" {
		return "attachment"
	}
	return name
}

func hashes(data []byte) (string, string) {
	md5sum, sha1sum := md5.Sum(data), sha1.Sum(data)
	return hex.EncodeToString(md5sum[:]), hex.EncodeToString(sha1sum[:])
}

func putFile(ctx context.Context, api *apiClient, address, mime string, data []byte) error {
	if _, err := validURL(address, "http", "https"); err != nil {
		return errors.New("QQ returned an invalid upload URL")
	}
	req, err := http.NewRequestWithContext(ctx, "PUT", address, bytes.NewReader(data))
	if err != nil {
		return err
	}
	if mime != "" {
		req.Header.Set("Content-Type", mime)
	}
	res, err := api.http.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return &apiError{status: res.StatusCode}
	}
	return nil
}

func uploadImage(ctx context.Context, api *apiClient, data []byte, name, mime string) (string, string, error) {
	name = fileName(name)
	name = strings.TrimSuffix(name, path.Ext(name)) + imageExtension(mime)
	md5sum, sha1sum := hashes(data)
	var prepared struct {
		ID  string `json:"upload_id"`
		URL string `json:"presigned_url"`
	}
	err := api.request(ctx, "POST", "/v2/media-images/prepare", map[string]any{
		"file_name": name, "file_size": len(data), "content_type": mime, "md5": md5sum, "sha1": sha1sum,
	}, &prepared)
	if err != nil {
		return "", "", err
	}
	if prepared.ID == "" {
		return "", "", errors.New("QQ image prepare returned no upload ID")
	}
	if err := putFile(ctx, api, prepared.URL, mime, data); err != nil {
		return "", "", err
	}
	var complete struct {
		ID  string `json:"image_id"`
		URL string `json:"url"`
	}
	err = api.request(ctx, "POST", "/v2/media-images/complete", map[string]string{"upload_id": prepared.ID, "md5": md5sum}, &complete)
	if err == nil && (complete.ID == "" || !strings.HasPrefix(complete.URL, "qqbot-media://image/v1/") || strings.ContainsAny(complete.URL, " ()\n\r\x00")) {
		err = errors.New("QQ image upload returned an invalid material reference")
	}
	return complete.ID, complete.URL, err
}

func uploadMedia(ctx context.Context, api *apiClient, group string, data []byte, name string, fileType int) (string, error) {
	if len(data) > 200<<20 {
		return "", errors.New("QQ attachment exceeds the 200 MiB platform limit")
	}
	name = fileName(name)
	body := map[string]any{"file_type": fileType, "file_name": name, "srv_send_msg": false}
	if len(data) <= 5<<20 {
		body["file_data"] = base64.StdEncoding.EncodeToString(data)
	} else {
		md5sum, sha1sum := hashes(data)
		md5head, _ := hashes(data[:min(len(data), 10002432)])
		var prepared struct {
			ID    string      `json:"upload_id"`
			Block json.Number `json:"block_size"`
			Parts []struct {
				Index int    `json:"index"`
				URL   string `json:"presigned_url"`
			} `json:"parts"`
		}
		if err := api.request(ctx, "POST", groupPath(group)+"/upload_prepare", map[string]any{
			"file_type": fileType, "file_name": name, "file_size": len(data), "md5": md5sum, "sha1": sha1sum, "md5_10m": md5head,
		}, &prepared); err != nil {
			return "", err
		}
		block, err := prepared.Block.Int64()
		if err != nil || block <= 0 || block > 200<<20 || prepared.ID == "" || int64(len(prepared.Parts)) != (int64(len(data))+block-1)/block {
			return "", errors.New("QQ returned an invalid chunk upload plan")
		}
		indices := make(map[int]bool)
		for _, part := range prepared.Parts {
			if part.Index < 1 || part.Index > len(prepared.Parts) || indices[part.Index] {
				return "", errors.New("QQ upload plan contains invalid or duplicate parts")
			}
			indices[part.Index] = true
		}
		for _, part := range prepared.Parts {
			start := (part.Index - 1) * int(block)
			chunk := data[start:min(start+int(block), len(data))]
			if err := putFile(ctx, api, part.URL, "", chunk); err != nil {
				return "", err
			}
			checksum, _ := hashes(chunk)
			if err := api.request(ctx, "POST", groupPath(group)+"/upload_part_finish", map[string]any{
				"upload_id": prepared.ID, "part_index": part.Index, "block_size": len(chunk), "md5": checksum,
			}, nil); err != nil {
				return "", err
			}
		}
		body["upload_id"] = prepared.ID
	}
	var reply struct {
		Info string `json:"file_info"`
	}
	if err := api.request(ctx, "POST", groupPath(group)+"/files", body, &reply); err != nil {
		return "", err
	}
	if reply.Info == "" {
		return "", errors.New("QQ upload returned no file_info")
	}
	return reply.Info, nil
}
