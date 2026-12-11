package lancache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Handler serves only verified files already committed to the cache directory.
func Handler(dir, origin string, key []byte) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/files/{digest}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Add("Vary", "Origin")
		if r.Header.Get("Origin") == origin {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Expose-Headers", "X-Fenfa-SHA256")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD")
				if r.Header.Get("Access-Control-Request-Private-Network") == "true" {
					w.Header().Set("Access-Control-Allow-Private-Network", "true")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		digest := r.PathValue("digest")
		query := r.URL.Query()
		name := query.Get("name")
		if !ValidDigest(digest) || !ValidTicket(key, digest, name, query.Get("ticket"), time.Now()) {
			http.Error(w, "invalid cache download link", http.StatusForbidden)
			return
		}
		file, err := os.Open(filepath.Join(dir, digest))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Fenfa-SHA256", digest)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		http.ServeContent(w, r, name, info.ModTime(), file)
	})
	return mux
}

func RunSync(ctx context.Context, dir, origin string, key []byte) {
	client := &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	for {
		if err := syncFiles(ctx, client, dir, origin, key); err != nil {
			log.Printf("[lan-cache] %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

func syncFiles(ctx context.Context, client *http.Client, dir, origin string, key []byte) error {
	feedCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(feedCtx, http.MethodGet, origin+FeedPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+FeedToken(key))
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("could not fetch release list")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("release list returned HTTP %d", resp.StatusCode)
	}
	var feed struct {
		OK   bool `json:"ok"`
		Data struct {
			Files []File `json:"files"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&feed); err != nil || !feed.OK || feed.Data.Files == nil || len(feed.Data.Files) > FeedLimit {
		return errors.New("invalid release list")
	}
	files := feed.Data.Files
	wanted := make(map[string]bool, len(files))
	for _, file := range files {
		u, err := url.Parse(file.URL)
		if !ValidDigest(file.SHA256) || file.Size <= 0 || err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			return errors.New("invalid file in release list")
		}
		wanted[file.SHA256] = true
	}
	for _, file := range files {
		dst := filepath.Join(dir, file.SHA256)
		if info, err := os.Stat(dst); err == nil && info.Mode().IsRegular() && info.Size() == file.Size {
			continue
		}
		if err := syncFile(ctx, client, dir, dst, file); err != nil {
			log.Printf("[lan-cache] sync %s: %v", file.SHA256, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && ValidDigest(entry.Name()) && !wanted[entry.Name()] {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func syncFile(ctx context.Context, client *http.Client, dir, dst string, file File) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, file.URL, nil)
	if err != nil {
		return errors.New("invalid S3 download URL")
	}
	resp, err := client.Do(req)
	if err != nil {
		return errors.New("could not download from S3")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("S3 returned HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(dir, ".download-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, hash), io.LimitReader(resp.Body, file.Size))
	_, endErr := io.CopyN(io.Discard, resp.Body, 1)
	closeErr := tmp.Close()
	if err != nil || closeErr != nil || !errors.Is(endErr, io.EOF) || written != file.Size || hex.EncodeToString(hash.Sum(nil)) != file.SHA256 {
		return errors.New("could not verify the downloaded file size and SHA-256")
	}
	return os.Rename(tmp.Name(), dst)
}
