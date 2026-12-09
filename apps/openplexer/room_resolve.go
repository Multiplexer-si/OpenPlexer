package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
	"github.com/multiplexer-si/openplexer/internal/daemon"
	"github.com/multiplexer-si/openplexer/internal/projects"
)

type roomResolution struct {
	Mode    string
	Binding daemon.ClaimBinding
	Source  daemon.ClaimSource
}

type roomEnvironment struct {
	UserHome string
	Home     string
}

func readHookSettings(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("hook settings must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("hook settings must be a regular file")
	}
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if len(data) > limit {
		return nil, errors.New("hook settings exceed the read budget")
	}
	return data, err
}

func roomStartupEntries(agent hook.Agent, cwd, user string) ([]hook.StartupEntry, error) {
	var entries []hook.StartupEntry
	seen := make(map[string]bool)
	read := func(path string) error {
		path = filepath.Clean(path)
		if seen[path] {
			return nil
		}
		seen[path] = true
		text, err := readHookSettings(path)
		if err != nil {
			return err
		}
		found, err := hook.StartupEntries(path, agent.Name, text)
		entries = append(entries, found...)
		return err
	}
	if err := read(agent.UserFile(agent.UserDir(os.Getenv, user))); err != nil {
		return nil, err
	}
	for dir := cwd; dir != user && filepath.Dir(dir) != dir; dir = filepath.Dir(dir) {
		if err := read(agent.ProjectFile(dir)); err != nil {
			return nil, err
		}
		if agent.Name == "claude-code" {
			if err := read(filepath.Join(dir, agent.ConfigDir, "settings.local.json")); err != nil {
				return nil, err
			}
		}
	}
	return entries, nil
}

// Resolve returns the Room binding, checkout root, and scope for a session
// with one managed startup entry. The policy gate has separate path rules.
func Resolve(agent hook.Agent, entries []hook.StartupEntry, cwd string, env roomEnvironment) (roomResolution, error) {
	var unrecognized []error
	var locations []string
	for _, entry := range entries {
		if !entry.Recognized {
			unrecognized = append(unrecognized, fmt.Errorf("unrecognized startup entry in %s", entry.File))
			continue
		}
		locations = append(locations, fmt.Sprintf("%s group %d entry %d", entry.File, entry.Group+1, entry.Index+1))
	}
	if len(unrecognized) > 0 {
		return roomResolution{}, errors.Join(unrecognized...)
	}
	if len(locations) > 1 {
		return roomResolution{}, fmt.Errorf("multiple managed startup entries in %s", strings.Join(locations, ", "))
	}
	if len(locations) == 0 || !filepath.IsAbs(cwd) {
		return roomResolution{}, errors.New("no managed startup entry or usable working directory")
	}
	cwd, _, err := projects.Directory(cwd)
	if err != nil {
		return roomResolution{}, errors.New("cannot resolve Room working directory")
	}

	startup := entries[0].Command
	var home, root string
	mode := "legacy"
	if startup.Portable {
		mode = "portable"
		registry, err := projects.Read(env.UserHome)
		if err != nil {
			return roomResolution{}, errors.New("cannot read the project registry")
		}
		project, err := registry.Lookup(cwd)
		if err != nil || project.CheckHome() != nil {
			return roomResolution{}, errors.New("no usable project registration")
		}
		home, root = project.Home, project.Root
	} else {
		home = startup.Home
		if home == "" {
			home = env.Home
		}
		if home == "" {
			home = filepath.Join(env.UserHome, ".openplexer")
		}
		home, _, err = projects.Directory(home)
		if err == nil {
			root, err = (command{home: home}).projectRoot(agent.Name, env.UserHome)(cwd)
		}
		if err != nil {
			return roomResolution{}, errors.New("cannot resolve legacy Room checkout")
		}
	}
	root, _, err = projects.Directory(root)
	if err != nil {
		return roomResolution{}, errors.New("cannot resolve Room checkout root")
	}
	scope, err := filepath.Rel(root, cwd)
	if err != nil || scope == ".." || strings.HasPrefix(scope, ".."+string(filepath.Separator)) {
		return roomResolution{}, errors.New("cannot resolve Room checkout scope")
	}
	binding, err := daemon.ReadClaimBinding(home)
	if err != nil {
		return roomResolution{}, errors.New("cannot read Room binding")
	}
	return roomResolution{Mode: mode, Binding: binding, Source: daemon.ClaimSource{Root: root, Scope: filepath.ToSlash(scope)}}, nil
}
