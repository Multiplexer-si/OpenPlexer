package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/multiplexer-si/openplexer/test/internal/agentcli"
)

func agentDir(env, dotDir string) (string, error) {
	if dir := os.Getenv(env); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, dotDir), nil
}

func agentConfigFingerprint() (map[string]string, error) {
	claudeDir, err := agentDir("CLAUDE_CONFIG_DIR", ".claude")
	if err != nil {
		return nil, err
	}
	authPath, err := agentcli.CodexAuthPath()
	if err != nil {
		return nil, err
	}
	// Claude-only runs may have no saved login entry. A dangling login link is an error.
	auth, err := os.Lstat(authPath)
	if err == nil && auth.Mode()&fs.ModeSymlink != 0 {
		auth, err = os.Stat(authPath)
		if err != nil {
			return nil, fmt.Errorf("identify saved Codex login target: %w", err)
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("identify saved Codex login: %w", err)
	}
	return fingerprint([]string{
		filepath.Join(claudeDir, ".credentials.json"),
		filepath.Join(claudeDir, "settings.json"),
		filepath.Join(claudeDir, "settings.local.json"),
		filepath.Join(claudeDir, "hooks"),
	}, auth)
}

func fingerprint(paths []string, auth fs.FileInfo) (map[string]string, error) {
	out := map[string]string{}
	for _, root := range paths {
		if _, err := os.Lstat(root); os.IsNotExist(err) {
			out[root] = "absent"
			continue
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			switch {
			case d.Type()&fs.ModeSymlink != 0:
				target, err := os.Readlink(path)
				out[path] = "link:" + target
				return err
			case d.IsDir():
				out[path] = "dir"
				return nil
			}
			// The saved Codex login may resolve to a file in a guarded Claude path.
			if auth != nil {
				info, err := d.Info()
				if err != nil {
					return err
				}
				if os.SameFile(info, auth) {
					return fmt.Errorf("saved Codex login resolves to guarded Claude path %s", path)
				}
			}
			file, err := os.Open(path)
			if err != nil {
				return err
			}
			defer file.Close()
			if auth != nil {
				info, err := file.Stat()
				if err != nil {
					return err
				}
				if os.SameFile(info, auth) {
					return fmt.Errorf("saved Codex login resolves to guarded Claude path %s", path)
				}
			}
			data, err := io.ReadAll(file)
			sum := sha256.Sum256(data)
			out[path] = "sha256:" + hex.EncodeToString(sum[:])
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("fingerprint %s: %w", root, err)
		}
	}
	return out, nil
}

func changed(before, after map[string]string) []string {
	var out []string
	for path, sum := range before {
		if after[path] != sum {
			out = append(out, path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
