// Command vendor refreshes the unmodified Apache Guacamole renderer sources.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "vendor:", err)
		os.Exit(1)
	}
}
func run() error {
	version := flag.String("version", "1.6.0", "upstream Guacamole release")
	checksum := flag.String("sha256", "8bc45675da96d7b6f39728160181e3d4ff3c08f460f6d26de5805b642bf13f2b", "release archive SHA256")
	archive := flag.String("archive", "", "use an already downloaded archive")
	output := flag.String("output", "libguacenc/vendor/guacamole", "destination directory")
	flag.Parse()
	url := "https://archive.apache.org/dist/guacamole/" + *version + "/source/guacamole-server-" + *version + ".tar.gz"
	var data []byte
	var err error
	if *archive != "" {
		data, err = os.ReadFile(*archive)
	} else {
		client := http.Client{Timeout: 2 * time.Minute}
		var resp *http.Response
		resp, err = client.Get(url)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("download: %s", resp.Status)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, 128<<20))
	}
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != *checksum {
		return fmt.Errorf("release SHA256 mismatch: got %x", sum)
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	files := map[string][]byte{}
	tr := tar.NewReader(gz)
	prefix := "guacamole-server-" + *version + "/"
	for {
		hdr, e := tr.Next()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		if hdr.Typeflag != tar.TypeReg || !strings.HasPrefix(hdr.Name, prefix) {
			continue
		}
		name := strings.TrimPrefix(hdr.Name, prefix)
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("invalid archive path %q", name)
		}
		data, e := io.ReadAll(tr)
		if e != nil {
			return e
		}
		files[name] = data
	}
	excluded := map[string]bool{"encode": true, "ffmpeg-compat": true, "guacenc": true, "video": true, "display-sync": true}
	selected := map[string]bool{}
	for name := range files {
		if path.Dir(name) == "src/guacenc" && path.Ext(name) == ".c" && !excluded[strings.TrimSuffix(path.Base(name), ".c")] {
			selected[name] = true
		}
	}
	for _, name := range []string{"error.c", "mem.c", "parser.c", "protocol.c", "socket.c", "socket-fd.c", "timestamp.c", "unicode.c", "wait-fd.c"} {
		selected["src/libguac/"+name] = true
	}
	includes := regexp.MustCompile(`(?m)^\s*#include\s*[<"]([^>"\n]+)`)
	pending := []string{}
	for name := range selected {
		pending = append(pending, name)
	}
	for len(pending) > 0 {
		name := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		body, ok := files[name]
		if !ok {
			return fmt.Errorf("missing upstream file %s", name)
		}
		for _, match := range includes.FindAllSubmatch(body, -1) {
			h := string(match[1])
			if h == "config.h" || h == "video.h" {
				continue
			}
			for _, candidate := range []string{path.Join(path.Dir(name), h), path.Join("src/libguac", h)} {
				if _, ok := files[candidate]; ok {
					if !selected[candidate] {
						selected[candidate] = true
						pending = append(pending, candidate)
					}
					break
				}
			}
		}
	}
	selected["LICENSE"] = true
	selected["NOTICE"] = true
	dest, err := filepath.Abs(*output)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".guacamole-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	names := []string{}
	for name := range selected {
		names = append(names, name)
	}
	sort.Strings(names)
	hashes := map[string]string{}
	for _, name := range names {
		body, ok := files[name]
		if !ok {
			return fmt.Errorf("missing upstream file %s", name)
		}
		target := filepath.Join(tmp, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err = os.WriteFile(target, body, 0644); err != nil {
			return err
		}
		sum := sha256.Sum256(body)
		hashes[name] = hex.EncodeToString(sum[:])
	}
	manifest := map[string]any{"version": *version, "url": url, "archive_sha256": *checksum, "files": hashes}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "upstream.json"), append(body, '\n'), 0644); err != nil {
		return err
	}
	backup := dest + ".previous"
	if _, err = os.Stat(backup); err == nil {
		return fmt.Errorf("remove stale backup first: %s", backup)
	}
	old := false
	if _, err = os.Stat(dest); err == nil {
		if err = os.Rename(dest, backup); err != nil {
			return err
		}
		old = true
	}
	if err = os.Rename(tmp, dest); err != nil {
		if old {
			os.Rename(backup, dest)
		}
		return err
	}
	if old {
		if err = os.RemoveAll(backup); err != nil {
			return err
		}
	}
	if *output == "libguacenc/vendor/guacamole" {
		config := "libguacenc/include/config.h"
		body, err := os.ReadFile(config)
		if err != nil {
			return err
		}
		re := regexp.MustCompile(`(?m)^#define VERSION ".*"$`)
		body = re.ReplaceAll(body, []byte(`#define VERSION "`+*version+`"`))
		if err = os.WriteFile(config, body, 0644); err != nil {
			return err
		}
	}
	fmt.Printf("Vendored %d unmodified files from Guacamole %s into %s\n", len(names), *version, dest)
	return nil
}
