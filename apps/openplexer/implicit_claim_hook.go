package main

import (
	"context"
	"encoding/json/jsontext"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
	"github.com/multiplexer-si/openplexer/internal/daemon"
	"github.com/multiplexer-si/openplexer/internal/projects"
)

func (c command) claimHook(agent hook.Agent, stage string) int {
	const budget = time.Second
	watchdog := time.AfterFunc(budget, func() { os.Exit(0) })
	defer watchdog.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	user, err := os.UserHomeDir()
	if err != nil {
		return exitOK
	}
	input, err := io.ReadAll(io.LimitReader(c.stdin, (1<<20)+1))
	if err != nil || len(input) > 1<<20 || !jsontext.Value(input).IsValid() {
		return exitOK
	}
	call, err := hook.ParseCall(input)
	if err != nil {
		return exitOK
	}
	if stage == hook.SessionEnd {
		if call.Event == "SessionEnd" {
			_ = daemon.EndClaimSession(ctx, user, agent.Name, call.Session)
		}
		return exitOK
	}
	targets := agent.PostToolTargets(input, call)
	if len(targets) > 0 {
		c.claimWrites(ctx, user, agent, call, targets)
	}
	return exitOK
}

func (c command) claimWrites(ctx context.Context, user string, agent hook.Agent, call hook.Call, targets []hook.WriteTarget) {
	if !filepath.IsAbs(call.Cwd) {
		return
	}
	cwd, _, err := projects.Directory(call.Cwd)
	if err != nil {
		return
	}
	user, _, err = projects.Directory(user)
	if err != nil {
		return
	}
	entries, err := roomStartupEntries(agent, cwd, user)
	if err != nil {
		return
	}
	env := roomEnvironment{UserHome: user, Home: os.Getenv("OPENPLEXER_HOME")}
	source, err := Resolve(agent, entries, cwd, env)
	if err != nil {
		return
	}

	var guards []hook.Guard
	if source.Mode == "portable" {
		registry, err := projects.Read(user)
		if err != nil {
			return
		}
		guards = projectGuards(registry, user)
	} else {
		guards = append(agentGuards(user), hook.Guard{Path: source.Binding.Home, Why: homeGuardReason})
		for _, guard := range guards {
			if !filepath.IsAbs(guard.Path) {
				guards = append(guards, hook.Guard{Path: filepath.Join(source.Source.Root, guard.Path), Why: guard.Why})
			}
		}
	}
	grouped := make(map[daemon.ClaimBinding][]string)
	for _, target := range targets {
		if ctx.Err() != nil {
			return
		}
		write, err := hook.ResolveWrite(target, cwd, user)
		if err != nil {
			continue
		}
		dir := filepath.Dir(write.Path)
		if info, err := os.Lstat(write.Path); err == nil && info.IsDir() {
			dir = write.Path
		}
		placed, err := Resolve(agent, entries, dir, env)
		if err != nil || placed.Binding.Epoch == "" || guardedClaimPath(write, guards, placed.Source.Root) {
			continue
		}
		path, err := filepath.Rel(placed.Source.Root, write.Path)
		if err != nil || path == ".." || strings.HasPrefix(path, ".."+string(filepath.Separator)) {
			continue
		}
		grouped[placed.Binding] = append(grouped[placed.Binding], filepath.ToSlash(path))
	}
	bindings := make([]daemon.ClaimBinding, 0, len(grouped))
	for binding := range grouped {
		bindings = append(bindings, binding)
	}
	slices.SortFunc(bindings, func(a, b daemon.ClaimBinding) int { return strings.Compare(a.Home, b.Home) })
	for _, binding := range bindings {
		_ = daemon.QueueImplicitClaims(ctx, user, agent.Name, call.Session, binding, source.Source, grouped[binding], c.now())
	}
}

func guardedClaimPath(write hook.ResolvedWrite, guards []hook.Guard, root string) bool {
	for _, guard := range guards {
		path := guard.Path
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		for _, resolved := range hook.ResolveGuardPaths(path) {
			if _, blocked := write.CheckGuard(resolved, guard.Why); blocked {
				return true
			}
		}
	}
	return false
}
